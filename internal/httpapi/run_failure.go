package httpapi

import (
	"net/http"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
)

// A failed turn is asked again where it failed, and reported as a bug in
// its project's action items. Retry needs runs:write and follows the
// inbox's rule for whom a turn is retried by; reporting needs runs:read, as
// rating a run does.
func (s *Server) runFailureRoutes(mux *routes) {
	mux.HandleFunc("POST /api/v1/runs/{id}/retry", s.authed(auth.RunsWrite, s.seenRun(s.retryRun)))
	mux.HandleFunc("POST /api/v1/runs/{id}/report", s.authed(auth.RunsRead, s.seenRun(s.reportRun)))
}

func (s *Server) retryRun(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	run, err := s.P.RetryRun(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, s.P.ShownRunAs(who, run))
}

func (s *Server) reportRun(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var body platform.RunReport
	if !decode(w, r, &body) {
		return
	}
	item, added, err := s.P.ReportRun(who, r.PathValue("id"), body)
	if err != nil {
		s.problem(w, err)
		return
	}
	status := http.StatusCreated
	if !added {
		status = http.StatusOK
	}
	ok(w, status, item)
}
