package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/urmzd/humagen/pkg/appstate"
	"github.com/urmzd/humagen/pkg/auth"
)

// A program that calls the API as itself, the Slack app above all, keeps
// here what it needs to recover when it starts again on another server
// (pkg/appstate). A record is the caller's own: its tenant and subject
// come from the principal, never from the request.

// appStateGroup is the caller's group a request names, or false after
// answering. Only a machine keeps app state: a person has no program to
// recover.
func appStateGroup(w http.ResponseWriter, r *http.Request, who auth.Principal) (appstate.Group, bool) {
	if who.Kind != auth.Machine {
		fail(w, http.StatusForbidden, "only a program that signs in as itself keeps app state")
		return appstate.Group{}, false
	}
	return appstate.Group{Tenant: who.Tenant, Owner: who.Subject, Scope: r.PathValue("scope"), Kind: r.PathValue("kind")}, true
}

func appStateProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, appstate.ErrInvalid):
		fail(w, http.StatusBadRequest, detail(err, appstate.ErrInvalid))
	case errors.Is(err, appstate.ErrFull):
		fail(w, http.StatusTooManyRequests, detail(err, appstate.ErrFull))
	default:
		fail(w, http.StatusInternalServerError, "app state could not be read or kept")
	}
}

func (s *Server) listAppState(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	g, okay := appStateGroup(w, r, who)
	if !okay {
		return
	}
	recs, err := s.P.AppState.List(r.Context(), g)
	if err != nil {
		appStateProblem(w, err)
		return
	}
	ok(w, http.StatusOK, appStateList{Records: orEmpty(recs)})
}

// appStateList is a group's records.
type appStateList struct {
	Records []appstate.Record `json:"records"`
}

// appStateInput is what a put keeps.
type appStateInput struct {
	Value json.RawMessage `json:"value"`
}

func (s *Server) putAppState(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	g, okay := appStateGroup(w, r, who)
	if !okay {
		return
	}
	var in appStateInput
	if !decode(w, r, &in) {
		return
	}
	rec, err := s.P.AppState.Put(r.Context(), g, r.PathValue("key"), in.Value, time.Now())
	if err != nil {
		appStateProblem(w, err)
		return
	}
	ok(w, http.StatusOK, rec)
}

func (s *Server) deleteAppState(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	g, okay := appStateGroup(w, r, who)
	if !okay {
		return
	}
	if err := s.P.AppState.Delete(r.Context(), g, r.PathValue("key")); err != nil {
		appStateProblem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
