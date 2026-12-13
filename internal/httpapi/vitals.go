package httpapi

import (
	"net/http"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/metrics"
)

// vitalsPattern is the route a browser reports its own measurements on.
const vitalsPattern = "POST /api/v1/vitals"

// vitalRoutes serve what a browser measured of the console. Any signed-in
// caller may report: a tab tells only of itself, and what it tells is kept
// as counts by page name, with no person and no tenant in them.
func (s *Server) vitalRoutes(mux *routes) {
	mux.HandleFunc(vitalsPattern, s.authed("", s.reportVitals))
}

// reportVitals keeps one page's measurements in the server's metrics
// (docs/reference/metrics.md). A server with no metrics takes the report
// and keeps nothing.
func (s *Server) reportVitals(w http.ResponseWriter, r *http.Request, _ auth.Principal) {
	var v metrics.Vitals
	if !decode(w, r, &v) {
		return
	}
	if !s.Metrics.Observe(v) {
		fail(w, http.StatusBadRequest, "a report names the console page it measured, in lower case")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
