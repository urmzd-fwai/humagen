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

// The routes name no record in their path: a scope, a kind and a key are
// names within the caller's own records, never an object of someone else's
// to find, so nothing they are given reaches another program's records.

// appStateCaller reports whether the caller keeps app state, or answers 403.
// Only a machine does: a person has no program to recover.
func appStateCaller(w http.ResponseWriter, who auth.Principal) bool {
	if who.Kind != auth.Machine {
		fail(w, http.StatusForbidden, "only a program that signs in as itself keeps app state")
		return false
	}
	return true
}

// appStateGroup is the caller's own group of a scope and a kind: its tenant
// and subject come from the principal.
func appStateGroup(who auth.Principal, scope, kind string) appstate.Group {
	return appstate.Group{Tenant: who.Tenant, Owner: who.Subject, Scope: scope, Kind: kind}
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
	if !appStateCaller(w, who) {
		return
	}
	q := r.URL.Query()
	recs, err := s.P.AppState.List(r.Context(), appStateGroup(who, q.Get("scope"), q.Get("kind")))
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

// appStateInput is what a put keeps, and under which of the caller's keys.
type appStateInput struct {
	Scope string          `json:"scope"`
	Kind  string          `json:"kind"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func (s *Server) putAppState(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !appStateCaller(w, who) {
		return
	}
	var in appStateInput
	if !decode(w, r, &in) {
		return
	}
	rec, err := s.P.AppState.Put(r.Context(), appStateGroup(who, in.Scope, in.Kind), in.Key, in.Value, time.Now())
	if err != nil {
		appStateProblem(w, err)
		return
	}
	ok(w, http.StatusOK, rec)
}

func (s *Server) deleteAppState(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !appStateCaller(w, who) {
		return
	}
	q := r.URL.Query()
	if err := s.P.AppState.Delete(r.Context(), appStateGroup(who, q.Get("scope"), q.Get("kind")), q.Get("key")); err != nil {
		appStateProblem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
