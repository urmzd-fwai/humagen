package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/metrics"
)

// The API is versioned in its path (RFC 0022, docs/rfcs/0022-api-conventions.md).
// Every route under /api is served under /api/v1, apart from the stable
// routes that callers outside Humagen hold: POST /api/a2a, POST /api/mcp,
// GET /api/discovery, GET /api/health and
// POST /api/connections/{provider}/callback. Each route the server answered
// under /api before /api/v1 stays as a deprecated alias of its successor
// (legacyRoutes): the successor's handler answers it, and every answer
// carries Deprecation (RFC 9745), Sunset (RFC 8594) and a successor-version
// Link. The contract, api/openapi.yaml, lists v1 and the stable routes only.

// legacyDeprecated and legacySunset are the dates every legacy answer
// carries: the day the legacy routes were deprecated, the day /api/v1
// ships, and the earliest day they may stop answering, 180 days later.
// Update both together if the merge slips past legacyDeprecated.
var (
	legacyDeprecated = time.Date(2026, time.December, 13, 0, 0, 0, 0, time.UTC)
	legacySunset     = legacyDeprecated.AddDate(0, 0, 180)
)

// legacyDocs explains the move to /api/v1 (the "deprecation" link relation).
const legacyDocs = "https://docs.withhumagen.com/api/#versions-and-deprecation"

// legacyRoute is one route the server answered before /api/v1, and the v1
// route that replaces it.
type legacyRoute struct {
	// pattern is the legacy route as it was registered: "GET /api/threads".
	pattern string
	// successor is the v1 route that answers in its place.
	successor string
	// as says how the successor answers it.
	as alias
}

// alias is how a legacy route is answered.
type alias int

const (
	// sameHandler: the successor's handler answers, as it answers v1.
	sameHandler alias = iota
	// sessionView, threadView and messageView: the legacy route is one of
	// the routes v1 merged into a sessions route (RFC 0022, "One
	// conversation, three APIs"). The successor's handler answers it in the
	// view it had: a session, a thread or a root message, whatever the
	// request's own view= says.
	sessionView
	threadView
	messageView
	// ownHandler: the legacy route keeps a handler of its own, registered
	// with routes.Legacy, because the merged successor checks a permission
	// it did not.
	ownHandler
)

// view is the view= of the successor a merged legacy route answers as, and
// whether it is one.
func (a alias) view() (string, bool) {
	switch a {
	case sessionView:
		return "", true
	case threadView:
		return "thread", true
	case messageView:
		return "message", true
	}
	return "", false
}

// legacyBySuccessor and legacyByPattern index legacyRoutes.
var legacyBySuccessor, legacyByPattern = func() (map[string][]legacyRoute, map[string]legacyRoute) {
	bySuccessor := map[string][]legacyRoute{}
	byPattern := map[string]legacyRoute{}
	for _, l := range legacyRoutes {
		if _, twice := byPattern[l.pattern]; twice {
			panic("httpapi: legacy route " + l.pattern + " is listed twice")
		}
		byPattern[l.pattern] = l
		bySuccessor[l.successor] = append(bySuccessor[l.successor], l)
	}
	return bySuccessor, byPattern
}()

// v1Of is the v1 route a registered pattern stands for: a legacy route's
// successor, or the pattern itself. Rules that name routes, such as a body
// limit, name the v1 route and hold for its legacy aliases too.
func v1Of(pattern string) string {
	if l, found := legacyByPattern[pattern]; found {
		return l.successor
	}
	return pattern
}

// routes is the server's mux as the route files register on it.
// HandleFunc registers a route, and beside it every legacy route whose
// successor it is, as a deprecated alias of the same handler.
type routes struct {
	*http.ServeMux
	s          *Server
	registered map[string]bool
}

func newRoutes(s *Server) *routes {
	return &routes{ServeMux: http.NewServeMux(), s: s, registered: map[string]bool{}}
}

// HandleFunc registers h for pattern, and for each legacy route that
// pattern succeeds.
func (m *routes) HandleFunc(pattern string, h http.HandlerFunc) {
	m.ServeMux.HandleFunc(pattern, h)
	m.registered[pattern] = true
	for _, l := range legacyBySuccessor[pattern] {
		if l.as == ownHandler {
			continue
		}
		m.Handle(l.pattern, m.s.deprecated(l, h))
		m.registered[l.pattern] = true
	}
}

// allowed lists the methods a route serves r's path by, the catch-all
// apart: what a 405 names in Allow.
func (m *routes) allowed(r *http.Request) []string {
	var out []string
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := &http.Request{Method: method, URL: r.URL, Host: r.Host, Header: http.Header{}}
		if _, pattern := m.Handler(probe); pattern != "" && pattern != "/api/" {
			out = append(out, method)
		}
	}
	return out
}

// Legacy registers a legacy route that keeps a handler of its own
// (ownHandler), deprecated like every other.
func (m *routes) Legacy(pattern string, h http.HandlerFunc) {
	l, found := legacyByPattern[pattern]
	if !found || l.as != ownHandler {
		panic("httpapi: " + pattern + " is not a legacy route with a handler of its own")
	}
	m.Handle(pattern, m.s.deprecated(l, h))
	m.registered[pattern] = true
}

// check panics on a legacy route left unregistered or whose successor is
// not registered, so a route renamed without its alias fails at start.
func (m *routes) check() {
	for _, l := range legacyRoutes {
		if !m.registered[l.successor] {
			panic("httpapi: the successor of legacy route " + l.pattern + ", " + l.successor + ", is not registered")
		}
		if !m.registered[l.pattern] {
			panic("httpapi: legacy route " + l.pattern + " is not registered")
		}
	}
}

// deprecated answers a legacy route with h, and tells the caller where the
// route went and until when it answers.
func (s *Server) deprecated(l legacyRoute, h http.Handler) http.Handler {
	deprecation := "@" + strconv.FormatInt(legacyDeprecated.Unix(), 10)
	sunset := legacySunset.Format(http.TimeFormat)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr := w.Header()
		hdr.Set("Deprecation", deprecation)
		hdr.Set("Sunset", sunset)
		hdr.Add("Link", fmt.Sprintf(`<%s>; rel="successor-version", <%s>; rel="deprecation"`, l.successorURL(r), legacyDocs))
		s.legacy.saw(s.Log, s.Metrics, r, l)
		if view, merged := l.as.view(); merged {
			r = r.WithContext(context.WithValue(r.Context(), viewKey{}, view))
		}
		h.ServeHTTP(w, r)
	})
}

// successorURL is the path of the successor for this request: its
// wildcards filled from the legacy route's, and the view it answers as.
func (l legacyRoute) successorURL(r *http.Request) string {
	_, path, _ := strings.Cut(l.successor, " ")
	var b strings.Builder
	for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		b.WriteByte('/')
		name, isWild := strings.CutPrefix(seg, "{")
		if !isWild {
			b.WriteString(seg)
			continue
		}
		name = strings.TrimSuffix(name, "}")
		if rest, many := strings.CutSuffix(name, "..."); many {
			parts := strings.Split(r.PathValue(rest), "/")
			for i, p := range parts {
				parts[i] = url.PathEscape(p)
			}
			b.WriteString(strings.Join(parts, "/"))
			continue
		}
		b.WriteString(url.PathEscape(r.PathValue(name)))
	}
	if view, _ := l.as.view(); view != "" {
		b.WriteString("?view=" + view)
	}
	return b.String()
}

// legacyLogEvery is how often each legacy route is logged at most.
const legacyLogEvery = time.Minute

// legacyUse counts and logs the calls to legacy routes, so whoever still
// makes them shows in production: every call in
// humagen_http_legacy_requests_total, and one log line per route a minute
// at most, with how many calls it stands for.
type legacyUse struct {
	mu     sync.Mutex
	routes map[string]legacyCount
}

type legacyCount struct {
	logged time.Time
	calls  int
}

func (u *legacyUse) saw(log *slog.Logger, m *metrics.Set, r *http.Request, l legacyRoute) {
	m.LegacyRequest(l.pattern, l.successor)
	now := time.Now()
	u.mu.Lock()
	if u.routes == nil {
		u.routes = map[string]legacyCount{}
	}
	c := u.routes[l.pattern]
	c.calls++
	due := now.Sub(c.logged) >= legacyLogEvery
	if due {
		u.routes[l.pattern] = legacyCount{logged: now}
	} else {
		u.routes[l.pattern] = c
	}
	u.mu.Unlock()
	if due && log != nil {
		agent := r.UserAgent()
		if len(agent) > 120 {
			agent = agent[:120]
		}
		log.Info("httpapi: legacy route", "method", r.Method, "route", l.pattern, "successor", l.successor,
			"calls", c.calls, "user_agent", agent)
	}
}

// viewKey carries the view a merged legacy route answers as.
type viewKey struct{}

// viewOf is the view a request to a merged v1 route asks for: the one a
// legacy alias answers as, else the query's view=.
func viewOf(r *http.Request) string {
	if v, ok := r.Context().Value(viewKey{}).(string); ok {
		return v
	}
	return r.URL.Query().Get("view")
}

// byView answers a sessions route that v1 merged from the thread and
// message routes (RFC 0022): the session view with no view=, and each
// other view by the handler that answered it before. The one shape all of
// them will share is the consolidation's to choose.
func byView(session handler, views map[string]handler) handler {
	names := make([]string, 0, len(views))
	for name := range views {
		names = append(names, name)
	}
	slices.Sort(names)
	refusal := "view is " + strings.Join(names, " or ") + ", or left out"
	return func(w http.ResponseWriter, r *http.Request, who auth.Principal) {
		v := viewOf(r)
		if v == "" {
			session(w, r, who)
			return
		}
		h, found := views[v]
		if !found {
			fail(w, http.StatusBadRequest, refusal)
			return
		}
		h(w, r, who)
	}
}
