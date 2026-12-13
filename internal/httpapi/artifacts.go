package httpapi

import (
	"github.com/urmzd/humagen/pkg/nativefiles"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/policy"
)

func (s *Server) artifactRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/artifacts", s.authed(auth.ArtifactsRead, s.listArtifacts))
	mux.HandleFunc("GET /api/v1/artifacts/{id}", s.authed(auth.ArtifactsRead, s.seenArtifact(s.getArtifact)))
	mux.HandleFunc("GET /api/v1/artifacts/{id}/versions", s.authed(auth.ArtifactsRead, s.seenArtifact(s.artifactVersions)))
	mux.HandleFunc("GET /api/v1/artifacts/{id}/content", s.authed(auth.ArtifactsRead, s.seenArtifact(s.artifactContent)))
	mux.HandleFunc("POST /api/v1/artifacts/{id}/promote-memory", s.authed(auth.RunsWrite, s.seenArtifact(s.promoteArtifactMemory)))
	mux.HandleFunc("POST /api/v1/artifacts/{id}/promote-knowledge", s.authed(auth.KnowledgeWrite, s.seenArtifact(s.promoteArtifactKnowledge)))
	mux.HandleFunc("GET /api/v1/artifacts/{id}/pdf", s.authed(auth.ArtifactsRead, s.seenArtifact(s.artifactPDF)))
	mux.HandleFunc("DELETE /api/v1/artifacts/{id}", s.authed(auth.ArtifactsWrite, s.seenArtifact(s.deleteArtifact)))
	mux.HandleFunc("GET /api/v1/storage", s.authed(auth.ArtifactsRead, s.storage))
}

// listArtifacts pages a tenant's published files, newest first, the latest
// version of each. project, agent, run, thread, kind, q, limit and before are
// optional. q matches part of a title.
func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	seer := s.P.Seer(who)
	query := artifacts.Query{
		Project: q.Get("project"), Agent: q.Get("agent"), Run: q.Get("run"), Thread: q.Get("thread"),
		Kind: artifacts.Kind(q.Get("kind")), Before: q.Get("before"), Title: q.Get("q"), Keep: seer.Artifact, ProjectOf: func(a artifacts.Artifact) string { return s.P.ShownArtifact(who.Tenant, a).Project },
	}
	if query.Kind != "" && !slices.Contains(artifacts.Kinds(), query.Kind) {
		fail(w, http.StatusBadRequest, "kind is not one this server knows")
		return
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "limit is a number above zero")
			return
		}
		query.Limit = n
	}
	page, next, err := s.P.Artifacts.Page(who.Tenant, query)
	if err != nil {
		fail(w, http.StatusBadRequest, "before is not a cursor this server issued")
		return
	}
	var cursor *string
	if next != "" {
		cursor = &next
	}
	ok(w, http.StatusOK, map[string]any{"artifacts": shownArtifacts(s.P, who.Tenant, page), "next": cursor})
}

func (s *Server) getArtifact(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	a, err := s.P.Artifacts.Get(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, s.P.ShownArtifact(who.Tenant, a))
}

func (s *Server) artifactVersions(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	versions, err := s.P.Artifacts.Versions(who.Tenant, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"versions": shownArtifacts(s.P, who.Tenant, versions)})
}

// inlineTypes are the only types ever shown in the browser from this origin.
// Each is inert: none can carry script. HTML and SVG are not here, and never
// will be, because a file an agent wrote from a stranger's text would then run
// as this application.
var inlineTypes = []string{"text/plain", "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf"}

// artifactContent serves an artifact's bytes. The caller's tenant and right
// are checked on every request, by the route and by the lookup: there is no
// link that works without them.
func (s *Server) artifactContent(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	a, body, err := s.P.OpenArtifact(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	a = s.P.ShownArtifact(who.Tenant, a)
	serveBytes(w, a.Title, a.Mime, a.SHA256, body, r.URL.Query().Get("inline") == "1")
}

// serveBytes writes a file a person or an agent made: a download as
// application/octet-stream, unless inline is asked for and what the bytes
// were found to be is one of inlineTypes. The ETag is the bytes' SHA-256.
func serveBytes(w http.ResponseWriter, name, found, sha string, body []byte, inline bool) {
	serveFileHeaders(w, name, found, sha, int64(len(body)), inline)
	_, _ = w.Write(body)
}

func serveFileHeaders(w http.ResponseWriter, name, found, sha string, size int64, inline bool) {
	h := w.Header()
	disposition, served := "attachment", "application/octet-stream"
	if inline && slices.Contains(inlineTypes, found) {
		disposition, served = "inline", found
		if found == "text/plain" {
			served = "text/plain; charset=utf-8"
		}
	}
	h.Set("Content-Type", served)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	// The browser must take the type as given, and whatever it does with the
	// bytes it does with no script, no network and no access to this origin.
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	h.Set("ETag", `"`+sha+`"`)
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) deleteArtifact(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.DeleteArtifact(r.Context(), who, r.PathValue("id")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// storage reports what a tenant has published and what it is allowed.
func (s *Server) storage(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	u, err := s.P.Artifacts.Usage(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	var limit *int64
	pols, err := s.P.Policies.List(who.Tenant)
	if err != nil {
		s.problem(w, err)
		return
	}
	for _, pol := range pols {
		if pol.Scope.Kind == policy.Tenant && pol.MaxStorage > 0 {
			limit = &pol.MaxStorage
		}
	}
	// What a project the caller cannot see holds is counted in the total,
	// and not named.
	seer := s.P.Seer(who)
	ok(w, http.StatusOK, map[string]any{
		"used_bytes": u.Bytes, "count": u.Count, "limit_bytes": limit,
		"by_project": orEmpty(slices.DeleteFunc(u.ByProject, func(sh artifacts.Share) bool { return !seer.Project(sh.Name) })),
		"by_agent":   orEmpty(slices.DeleteFunc(u.ByAgent, func(sh artifacts.Share) bool { return !seer.Agent(sh.Name) })),
	})
}

// artifactPDF exports only the exact read-confined saved version.
func (s *Server) artifactPDF(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	artifact, bytes, err := s.P.OpenArtifact(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	pdf, err := nativefiles.ExportPDF(artifact.Title, bytes)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSuffix(artifact.Title, path.Ext(artifact.Title)) + ".pdf"
	header := w.Header()
	header.Set("Content-Type", "application/pdf")
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Cache-Control", "private, no-store")
	header.Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdf)
}

func (s *Server) promoteArtifactKnowledge(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Accepted bool   `json:"accepted"`
		Version  int    `json:"version"`
		Source   string `json:"source"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Accepted {
		fail(w, http.StatusBadRequest, "Review and accept this version before promoting it.")
		return
	}
	document, err := s.P.PromoteArtifactKnowledge(r.Context(), who, r.PathValue("id"), body.Version, body.Source)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, document)
}

func shownArtifacts(p *platform.Platform, tenant string, list []artifacts.Artifact) []artifacts.Artifact {
	out := make([]artifacts.Artifact, len(list))
	for i, a := range list {
		out[i] = p.ShownArtifact(tenant, a)
	}
	return out
}

func (s *Server) promoteArtifactMemory(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body struct {
		Accepted bool `json:"accepted"`
		Version  int  `json:"version"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Accepted {
		fail(w, http.StatusBadRequest, "Review and accept this version before suggesting it as memory.")
		return
	}
	note, err := s.P.PromoteArtifactMemory(r.Context(), who, r.PathValue("id"), body.Version)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, note)
}
