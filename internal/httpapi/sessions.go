package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/threads"
)

func (s *Server) sessionRoutes(mux *routes) {
	// v1 merged the thread routes into these four (RFC 0022): view=thread
	// answers as the thread route did, and view=message lists roots as
	// GET /api/messages did.
	mux.HandleFunc("POST /api/v1/sessions", s.authed(auth.RunsWrite, byView(s.startSession, map[string]handler{"thread": s.startThread})))
	mux.HandleFunc("GET /api/v1/sessions", s.authed(auth.RunsRead, byView(s.listSessions, map[string]handler{"thread": s.listThreads, "message": s.listMessages})))
	mux.HandleFunc("GET /api/v1/sessions/options", s.authed(auth.RunsRead, s.sessionOptions))
	// A workspace's own sandbox images (internal/platform/images.go).
	mux.HandleFunc("GET /api/v1/images", s.authed(auth.RunsRead, s.listImages))
	mux.HandleFunc("POST /api/v1/images", s.authed(auth.ClientsWrite, s.addImage))
	mux.HandleFunc("PATCH /api/v1/images/{id}", s.authed(auth.ClientsWrite, s.changeImage))
	mux.HandleFunc("DELETE /api/v1/images/{id}", s.authed(auth.ClientsWrite, s.removeImage))
	mux.HandleFunc("GET /api/v1/sessions/{id}/browser", s.authed(auth.RunsRead, s.seenSession(s.sessionBrowserAvailable)))
	mux.HandleFunc("GET /api/v1/sessions/{id}", s.authed(auth.RunsRead, byView(s.seenSession(s.getSession), map[string]handler{"thread": s.seenThread(s.getThread)})))
	mux.HandleFunc("POST /api/v1/sessions/{id}/messages", s.authed(auth.RunsWrite, byView(s.seenSession(s.postSession), map[string]handler{"thread": s.seenThread(s.postMessage)})))
	mux.HandleFunc("POST /api/v1/sessions/{id}/side", s.authed(auth.RunsWrite, s.seenSession(s.openSideThread)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/stream", s.authed(auth.RunsRead, s.seenSession(s.sessionEvents)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/stop", s.authed(auth.RunsWrite, s.seenSession(s.stopSession)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/browser", s.authed(auth.RunsWrite, s.seenSession(s.sessionBrowser)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/participants", s.authed(auth.RunsWrite, s.seenSession(s.inviteSession)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/handoff", s.authed(auth.RunsWrite, s.seenSession(s.handOffSession)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/links", s.authed(auth.RunsWrite, s.seenSession(s.linkSession)))
	mux.HandleFunc("PUT /api/v1/sessions/{id}/messages/{mid}/feedback", s.authed(auth.RunsRead, s.seenSession(s.sessionFeedback)))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}/messages/{mid}/feedback", s.authed(auth.RunsRead, s.seenSession(s.deleteSessionFeedback)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/alerts", s.authed(auth.AlertsWrite, s.seenSession(s.createSessionAlert)))
	mux.HandleFunc("PATCH /api/v1/alerts/{id}", s.authed(auth.AlertsWrite, s.seenAlert(s.patchAlert)))
	mux.HandleFunc("POST /api/v1/alerts/{id}/review", s.authed(auth.RunsWrite, s.seenAlert(s.reviewAlert)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages/{mid}/attachments/{n}", s.authed(auth.RunsRead, s.seenSession(s.messageAttachment(false))))
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages/{mid}/attachments/{n}/content", s.authed(auth.RunsRead, s.seenSession(s.messageAttachment(true))))
	s.conversationMemoryRoutes(mux)
}

// messageAttachment opens a text preview or downloads a retained attachment.
func (s *Server) messageAttachment(download bool) handler {
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 0 {
			fail(w, http.StatusBadRequest, "n must be a file's index")
			return
		}
		if download {
			a, file, err := s.P.OpenMessageAttachment(r.Context(), who, r.PathValue("id"), r.PathValue("mid"), n)
			if err != nil {
				s.problem(w, err)
				return
			}
			defer func() { _ = file.Close() }()
			serveFileHeaders(w, a.Label(), a.MediaType, a.Digest, a.Size, false)
			_, _ = io.CopyN(w, file, a.Size)
			return
		}
		text, err := s.P.MessageAttachment(r.Context(), who, r.PathValue("id"), r.PathValue("mid"), n)
		if err != nil {
			s.problem(w, err)
			return
		}
		ok(w, http.StatusOK, text)
	}
}

// reviewAlert opens the session where the caller reviews an alert, which
// starts with the agent's recap of it.
func (s *Server) reviewAlert(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	v, started, err := s.P.ReviewAlert(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	status := http.StatusOK
	if started {
		status = http.StatusCreated
	}
	ok(w, status, v)
}
func (s *Server) seenSession(next handler) handler {
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		if !s.P.SeesSession(who, r.PathValue("id")) {
			notFound(w)
			return
		}
		next(w, r, who)
	}
}
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.SessionInput
	if !decode(w, r, &in) {
		return
	}
	if in.Surface != nil {
		v, started, err := s.P.StartSurfaceSession(r.Context(), who, in)
		if err != nil {
			s.problem(w, err)
			return
		}
		status := http.StatusOK
		if started {
			status = http.StatusCreated
		}
		ok(w, status, v)
		return
	}
	v, err := s.P.StartSession(r.Context(), who, in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, v)
}

// openSideThread opens a private side thread from a session, for the
// person who asks, with one agent (platform.OpenSideThread).
func (s *Server) openSideThread(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.SideInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.P.OpenSideThread(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, v)
}
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	limit := 50
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 200 {
			fail(w, 400, "limit is between 1 and 200")
			return
		}
		limit = n
	}
	if q.Has("roots") && q.Get("roots") != "true" && q.Get("roots") != "false" {
		fail(w, 400, "roots is true or false")
		return
	}
	if q.Has("mine") && q.Get("mine") != "true" && q.Get("mine") != "false" {
		fail(w, 400, "mine is true or false")
		return
	}
	query := platform.SessionQuery{
		Parent: q.Get("parent"), Agent: q.Get("agent"), Project: q.Get("project"), Status: q.Get("status"),
		Roots: q.Get("roots") == "true", Mine: q.Get("mine") == "true",
	}
	if q.Has("include_shared") {
		if v := q.Get("include_shared"); v != "true" && v != "false" {
			fail(w, 400, "include_shared is true or false")
			return
		}
		query.IncludeShared = q.Get("include_shared") == "true"
		if query.IncludeShared && (!query.Roots || !query.Mine) {
			fail(w, 400, "include_shared requires roots=true and mine=true")
			return
		}
	}
	ids, named := namedIDs(w, r)
	if !named {
		return
	}
	if ids != nil {
		// The sessions named that the query keeps, as a page shows them:
		// there is no next page, so a cursor or a size is not taken.
		if q.Has("after") || q.Has("limit") {
			fail(w, 400, "id takes no after or limit")
			return
		}
		found, err := s.P.SessionsByID(r.Context(), who, query, ids)
		if err != nil {
			s.problem(w, err)
			return
		}
		ok(w, 200, map[string]any{"sessions": found, "next": ""})
		return
	}
	page, next, err := s.P.SessionsPage(r.Context(), who, query, limit, q.Get("after"))
	if errors.Is(err, threads.ErrCursor) {
		fail(w, 400, "after is not the next of a page of sessions")
		return
	}
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, 200, map[string]any{"sessions": page, "next": next})
}
func (s *Server) getSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	q := r.URL.Query()
	if q.Has("summary") && q.Get("summary") != "true" && q.Get("summary") != "false" {
		fail(w, 400, "summary is true or false")
		return
	}
	v, err := s.P.ReadSession(r.Context(), who, r.PathValue("id"), q.Get("since"), q.Get("before"), q.Get("summary") == "true", q.Get("around"))
	if err != nil {
		s.problem(w, err)
		return
	}
	if mid := q.Get("delivery"); mid != "" && s.browserCall(r) {
		v.Delivery = s.P.RelayStatus(who, r.PathValue("id"), mid)
	}
	ok(w, 200, v)
}
func (s *Server) postSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.SessionPostInput
	if !decode(w, r, &in) {
		return
	}
	if in.Relay != nil && !s.browserCall(r) {
		s.problem(w, platform.ErrForbidden)
		return
	}
	v, err := s.P.PostSession(r.Context(), who, r.PathValue("id"), in.MessageInput, in.SessionMessageOptions)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, 201, v)
}
func (s *Server) stopSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Children bool `json:"children"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.P.StopSession(r.Context(), who, r.PathValue("id"), in.Children); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) inviteSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Person string `json:"person"`
	}
	if !decode(w, r, &in) {
		return
	}
	th, err := s.P.SessionRecord(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	_, err = s.P.SetParticipants(r.Context(), who, th.ID, platform.ParticipantsUpdate{Version: th.Version, Add: []threads.Participant{{Kind: threads.Person, Name: in.Person}}})
	if err != nil {
		s.problem(w, err)
		return
	}
	v, err := s.P.ReadSession(r.Context(), who, th.ID, "", "", false)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, 200, v)
}

// handOffSession hands the session to another agent from now on, recorded in
// its transcript.
func (s *Server) handOffSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Agent string `json:"agent"`
	}
	if !decode(w, r, &in) {
		return
	}
	v, err := s.P.HandOff(r.Context(), who, r.PathValue("id"), in.Agent)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, v)
}

func (s *Server) linkSession(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in struct {
		Target string `json:"target"`
		Kind   string `json:"kind"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.P.LinkSession(r.Context(), who, r.PathValue("id"), in.Target, in.Kind); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) sessionFeedback(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.sessionFeedbackRun(w, r, who) {
		return
	}
	s.putFeedback(w, r, who)
}
func (s *Server) deleteSessionFeedback(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if !s.sessionFeedbackRun(w, r, who) {
		return
	}
	s.deleteFeedback(w, r, who)
}
func (s *Server) sessionFeedbackRun(w http.ResponseWriter, r *http.Request, who auth.Principal) bool {
	run, err := s.P.Runs.Get(who.Tenant, r.PathValue("mid"))
	if err != nil || run.Thread != r.PathValue("id") || !s.P.Seer(who).Run(run) {
		notFound(w)
		return false
	}
	r.SetPathValue("id", run.ID)
	return true
}

// A stream cursor tracks every run independently. Sequence numbers are per run,
// so a single numeric cursor would lose events when a child starts at sequence 1.
type sessionStreamCursor struct {
	Runs     map[string]uint64 `json:"r"`
	Snapshot string            `json:"s,omitempty"`
	Retired  time.Time         `json:"t,omitzero"`
	Before   time.Time         `json:"b,omitzero"`
}

func (s *Server) sessionEvents(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	cur := sessionStreamCursor{Runs: map[string]uint64{}}
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || len(b) > 32768 || json.Unmarshal(b, &cur) != nil || len(cur.Runs) > 200 {
			fail(w, 400, "Last-Event-ID is not a session cursor")
			return
		}
		if cur.Runs == nil {
			cur.Runs = map[string]uint64{}
		}
	}
	id := r.PathValue("id")
	stream, err := s.P.Subscribe(r.Context(), who.Tenant, platform.EventFilter{})
	if err != nil {
		s.problem(w, err)
		return
	}
	defer func() { _ = stream.Close() }()
	posts, unwatch := s.P.WatchThreads(who.Tenant)
	defer unwatch()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	emit := func(kind string, v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		cursor, _ := json.Marshal(cur)
		_, err = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", base64.RawURLEncoding.EncodeToString(cursor), kind, data)
		if err != nil {
			return err
		}
		return rc.Flush()
	}
	snapshot := func(kind string, force bool) error {
		v, err := s.P.ReadSession(r.Context(), who, id, "", "", false)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(v)
		h := sha256.Sum256(b)
		hash := base64.RawURLEncoding.EncodeToString(h[:])
		if hash == cur.Snapshot && !force {
			return nil
		}
		cur.Snapshot = hash
		return emit(kind, v)
	}
	if err = snapshot("session", false); err != nil {
		return
	}
	if err = rc.Flush(); err != nil {
		return
	}
	events := make(chan event.Envelope)
	go func() {
		defer close(events)
		for {
			e, err := stream.Recv(r.Context())
			if err != nil {
				return
			}
			select {
			case events <- e:
			case <-r.Context().Done():
				return
			}
		}
	}()
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	gate := newRunGate(r.Context(), s.P, who)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !s.P.SeesSession(who, id) {
				return
			}
			if _, err = fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			if err = rc.Flush(); err != nil {
				return
			}
		case _, ok := <-posts:
			if !ok {
				return
			}
			if err = snapshot("session", false); err != nil {
				return
			}
		case e, ok := <-events:
			if !ok {
				return
			}
			if !gate.seen(e.Run) {
				continue
			}
			run, err := s.P.Runs.Get(who.Tenant, e.Run)
			if err != nil {
				// This replica may authorize an in-flight admission before
				// its durable projection exists. Preserve its first event too.
				if !s.P.AwaitRunRecord(r.Context(), who.Tenant, e.Run, runRecordWait) {
					continue
				}
				run, err = s.P.Runs.Get(who.Tenant, e.Run)
				if err != nil || !gate.seen(e.Run) {
					continue
				}
			}
			belongs := run.Thread == id
			if !belongs {
				th, err := s.P.Threads.Get(who.Tenant, run.Thread)
				belongs = err == nil && th.Session != nil && th.Session.Parent == id
			}
			if !belongs || !s.P.SeesSession(who, id) || !s.P.CitationEventVisible(who, e) {
				continue
			}
			if e.Type == event.TypeFeedback {
				if err = snapshot("session", false); err != nil {
					return
				}
				continue
			}
			if e.Seq <= cur.Runs[e.Run] {
				continue
			}
			if len(cur.Runs) >= 200 && cur.Runs[e.Run] == 0 {
				// Retire completed runs behind a bounded watermark. A reset
				// snapshot replaces their deltas, including history pages that
				// a client may need to reload. Active run positions survive.
				for id := range cur.Runs {
					old, err := s.P.Runs.Get(who.Tenant, id)
					if err == nil && old.Status.Terminal() {
						if old.UpdatedAt.After(cur.Retired) {
							cur.Retired = old.UpdatedAt
						}
						delete(cur.Runs, id)
					}
				}
				if len(cur.Runs) >= 200 {
					// More concurrent runs than fit the header: explicitly
					// replace transient deltas rather than disconnect forever.
					cur.Before = time.Now().UTC()
					cur.Runs = map[string]uint64{}
				}
				if err = snapshot("session-reset", true); err != nil {
					return
				}
			}
			if !e.Time.After(cur.Before) || (run.Status.Terminal() && !run.UpdatedAt.After(cur.Retired) && cur.Runs[e.Run] == 0) {
				// Projection may have settled after the reset snapshot.
				if run.Status.Terminal() {
					if err = snapshot("session", false); err != nil {
						return
					}
				}
				continue
			}
			v, shown := s.P.ShownAPI(who, e)
			if !shown {
				continue
			}
			cur.Runs[e.Run] = e.Seq
			if err = emit("run", shownEvent(s.P.Names(who.Tenant), v)); err != nil {
				return
			}
			if e.Type == event.TypeCompleted || e.Type == event.TypeFailed || e.Type == event.TypeParked {
				if err = snapshot("session", false); err != nil {
					return
				}
			}
		}
	}
}

// sessionOptions lists what a person may choose when starting a session. The
// tenant is the principal's.
func (s *Server) sessionOptions(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	opts, err := s.P.SessionOptions(r.Context(), who)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, opts)
}

// sessionBrowserAvailable says whether the session has a browser to look at.
func (s *Server) sessionBrowserAvailable(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	v, err := s.P.SessionBrowserAvailability(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, v)
}

func (s *Server) listImages(w http.ResponseWriter, _ *http.Request, who auth.Principal) {
	imgs, err := s.P.ListImages(who)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, map[string]any{"images": imgs, "registries": s.P.ImageRegistries()})
}

func (s *Server) addImage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ImageInput
	if !decode(w, r, &in) {
		return
	}
	img, err := s.P.AddImage(r.Context(), who, in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, img)
}

func (s *Server) changeImage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ImageChange
	if !decode(w, r, &in) {
		return
	}
	img, err := s.P.ChangeImage(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusOK, img)
}

func (s *Server) removeImage(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.RemoveImage(r.Context(), who, r.PathValue("id")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
