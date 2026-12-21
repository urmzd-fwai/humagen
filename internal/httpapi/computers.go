package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/urmzd/humagen/internal/computer"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
)

func (s *Server) computerRoutes(mux *routes) {
	mux.HandleFunc("GET /api/v1/sessions/{id}/computers", s.authed(auth.RunsWrite, s.seenSession(s.listComputers)))
	mux.HandleFunc("POST /api/v1/sessions/{id}/computers", s.authed(auth.RunsWrite, s.seenSession(s.startComputer)))
	mux.HandleFunc("DELETE /api/v1/sessions/{id}/computers/{computer}", s.authed(auth.RunsWrite, s.seenSession(s.stopComputer)))
	mux.HandleFunc("GET /api/v1/sessions/{id}/computers/{computer}/connect", s.authed(auth.RunsWrite, s.seenSession(s.connectComputer)))
}

type sessionComputers struct {
	Computers []platform.Computer      `json:"computers"`
	Classes   []platform.ComputerClass `json:"classes"`
}

func (s *Server) listComputers(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	rows, err := s.P.ListComputers(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.problem(w, err)
		return
	}
	if rows == nil {
		rows = []platform.Computer{}
	}
	classes := s.P.ComputerClasses()
	if classes == nil {
		classes = []platform.ComputerClass{}
	}
	ok(w, http.StatusOK, sessionComputers{Computers: rows, Classes: classes})
}

func (s *Server) startComputer(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	var in platform.ComputerInput
	if !decode(w, r, &in) {
		return
	}
	row, err := s.P.StartComputer(r.Context(), who, r.PathValue("id"), in)
	if err != nil {
		s.problem(w, err)
		return
	}
	ok(w, http.StatusCreated, row)
}

func (s *Server) stopComputer(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	if err := s.P.StopComputer(r.Context(), who, r.PathValue("id"), r.PathValue("computer")); err != nil {
		s.problem(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// computerOrigin checks the console's precise origin, including scheme and
// port. Only a non-browser client authenticating with a bearer may omit it.
func computerOrigin(r *http.Request, public string) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return len(r.Header.Values("Cookie")) == 0 && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if len(origins) != 1 {
		return false
	}
	o, err := url.Parse(origins[0])
	if err != nil || o.User != nil || o.Hostname() == "" || o.Path != "" || o.RawQuery != "" || o.Fragment != "" || o.ForceQuery || (o.Scheme != "http" && o.Scheme != "https") {
		return false
	}
	if public == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		public = scheme + "://" + r.Host
	}
	p, err := url.Parse(public)
	return err == nil && p.Scheme == o.Scheme && strings.EqualFold(hostPort(p), hostPort(o))
}

var computerTab = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// A tab identifier is caller-chosen. Bound all streams per leased computer
// before allocating any display workers or SSH handshakes.
type computerStreams struct {
	mu    sync.Mutex
	count map[string]int
}

func (c *computerStreams) acquire(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.count[id] >= 12 {
		return false
	}
	if c.count == nil {
		c.count = make(map[string]int)
	}
	c.count[id]++
	return true
}

func (c *computerStreams) release(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count[id]--
	if c.count[id] == 0 {
		delete(c.count, id)
	}
}

func (s *Server) connectComputer(w http.ResponseWriter, r *http.Request, who auth.Principal) {
	session, id := r.PathValue("id"), r.PathValue("computer")
	q, err := url.ParseQuery(r.URL.RawQuery)
	kind, tab := q.Get("kind"), q.Get("tab")
	if err != nil || len(q) != 2 || len(q["kind"]) != 1 || len(q["tab"]) != 1 || !computerTab.MatchString(tab) {
		fail(w, http.StatusBadRequest, "choose a connection and a tab")
		return
	}
	switch kind {
	case "browser", "desktop", "terminal", "ssh":
	default:
		fail(w, http.StatusBadRequest, "unknown connection")
		return
	}
	upgrade := r.Header.Get("Upgrade") != ""
	if upgrade && !computerOrigin(r, s.P.PublicURL()) {
		fail(w, http.StatusForbidden, "connect from this console's own address")
		return
	}
	inst, lifetime, err := s.P.ComputerInstance(r.Context(), who, session, id)
	if err != nil {
		s.problem(w, err)
		return
	}
	if !upgrade {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.streams.acquire(id) {
		fail(w, http.StatusTooManyRequests, "close a computer connection and try again")
		return
	}
	defer s.streams.release(id)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	// computerOrigin above compares the public origin behind a reverse proxy.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ctx, cancel := context.WithCancel(lifetime)
	defer cancel()
	// Keep the signed request for re-authentication without the HTTP
	// cancellation attached to the upgraded connection.
	check := r.Clone(context.WithoutCancel(r.Context()))
	go s.watchComputer(ctx, cancel, check, who, session, id)
	detach := context.AfterFunc(ctx, func() { _ = ws.CloseNow() })
	defer detach()
	s.Log.Info("httpapi: computer connection", "tenant", who.Tenant, "subject", who.Subject, "computer", id, "kind", kind)
	switch kind {
	case "browser", "desktop":
		err = computer.Desktop(ctx, lifetime, ws, inst, kind, tab)
	case "terminal", "ssh":
		var terms *computer.Terminals
		terms, _, err = s.P.ComputerTerminals(ctx, who, session, id)
		if err == nil {
			if kind == "terminal" {
				err = terms.Serve(ctx, tab, ws)
			} else {
				err = terms.SSH(ctx, websocket.NetConn(ctx, ws, websocket.MessageBinary))
			}
		}
	}
	if err != nil {
		_ = ws.Close(websocket.StatusInternalError, "computer connection ended")
		return
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")
}

// A WebSocket is still subject to sign-out, removal from the project and
// other permission changes. Never trust an earlier grant for the whole lease.
func (s *Server) watchComputer(ctx context.Context, cancel context.CancelFunc, r *http.Request, owner auth.Principal, session, id string) {
	defer cancel()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, done := context.WithTimeout(r.Context(), 3*time.Second)
			who, err := s.Authn.Authenticate(r.WithContext(check))
			if err != nil || who.Kind != owner.Kind || who.Subject != owner.Subject || who.Tenant != owner.Tenant || !who.Can(auth.RunsWrite) {
				done()
				return
			}
			_, _, err = s.P.ComputerInstance(check, who, session, id)
			done()
			if err != nil {
				return
			}
		}
	}
}
