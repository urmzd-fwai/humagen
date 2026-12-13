package httpapi

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// fillPattern is a path with each wildcard of the pattern it was made from set to
// a value: "x1", or the path's rest for a {name...}.
func fillPattern(pattern string) string {
	_, path, _ := strings.Cut(pattern, " ")
	segs := strings.Split(path, "/")
	for i, seg := range segs {
		if strings.HasPrefix(seg, "{") {
			segs[i] = "x1"
		}
	}
	return strings.Join(segs, "/")
}

// legacyOps is the contract as it was before /api/v1: each operation under
// every legacy route it succeeds, by that route's method and path, and each
// stable route as it is. A sweep whose fixtures are named by the old paths
// reaches every handler through its legacy route, as it did before.
func legacyOps(s *apiSpec) map[string]specOp {
	out := map[string]specOp{}
	for key, op := range s.ops {
		aliases := legacyBySuccessor[key]
		if len(aliases) == 0 {
			out[key] = op
			continue
		}
		for _, l := range aliases {
			old := op
			old.method, old.path, _ = strings.Cut(l.pattern, " ")
			out[l.pattern] = old
		}
	}
	return out
}

// Every legacy route answers, signed in or not, with Deprecation, Sunset and
// a Link to its successor, the successor's wildcards filled from its own
// (RFC 0022, rule 28). v1 and the stable routes carry none of them.
func TestEveryLegacyRouteSaysItIsDeprecated(t *testing.T) {
	f := newFixture(t)
	wantLink := func(l legacyRoute) string {
		successor := fillPattern(l.successor)
		if view, _ := l.as.view(); view != "" {
			successor += "?view=" + view
		}
		return "<" + successor + `>; rel="successor-version", <` + legacyDocs + `>; rel="deprecation"`
	}
	for _, l := range legacyRoutes {
		method, _, _ := strings.Cut(l.pattern, " ")
		res, _ := f.do(t, nil, method, fillPattern(l.pattern), "", "{}", "Accept", "application/json")
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a credential = %d, want 401 from its successor's handler", l.pattern, res.StatusCode)
		}
		if got := res.Header.Get("Deprecation"); got != "@1797120000" {
			t.Errorf("%s: Deprecation = %q, want @1797120000 (2026-12-13)", l.pattern, got)
		}
		if got := res.Header.Get("Sunset"); got != "Fri, 11 Jun 2027 00:00:00 GMT" {
			t.Errorf("%s: Sunset = %q, want 180 days after the deprecation", l.pattern, got)
		}
		if got := res.Header.Values("Link"); !slices.Contains(got, wantLink(l)) {
			t.Errorf("%s: Link = %q, want %q", l.pattern, got, wantLink(l))
		}
	}
	var plain []string
	for key := range loadSpec(t).ops {
		plain = append(plain, key)
	}
	slices.Sort(plain)
	// No v1 or stable route answers as deprecated (retired expert routing
	// does, from its handler, which a caller with no credential never
	// reaches).
	for _, r := range plain {
		if strings.HasPrefix(r, "GET /auth/") || strings.HasPrefix(r, "GET /go/") || strings.HasSuffix(r, "/stream") || strings.HasSuffix(r, " /api/v1/events") {
			continue
		}
		method, _, _ := strings.Cut(r, " ")
		res, _ := f.do(t, nil, method, fillPattern(r), "", "{}", "Accept", "application/json")
		if res.Header.Get("Deprecation") != "" || res.Header.Get("Sunset") != "" || len(res.Header.Values("Link")) != 0 {
			t.Errorf("%s answered as deprecated: %v", r, res.Header)
		}
	}
}

// A method v1 changed answers 405 on v1, with Allow naming the new one,
// not 404: the path is a route, only the method is not. The legacy route
// still takes the old method.
func TestAMethodV1ChangedAnswers405WithAllow(t *testing.T) {
	f := newFixture(t)
	changed := 0
	for _, l := range legacyRoutes {
		old, _, _ := strings.Cut(l.pattern, " ")
		method, _, _ := strings.Cut(l.successor, " ")
		if old == method {
			continue
		}
		changed++
		res, out := f.do(t, nil, old, fillPattern(l.successor), "", "{}")
		if res.StatusCode != http.StatusMethodNotAllowed || out["code"] != "method_not_allowed" {
			t.Errorf("%s %s = %d %v, want 405 method_not_allowed", old, fillPattern(l.successor), res.StatusCode, out)
		}
		if allow := res.Header.Get("Allow"); !strings.Contains(allow, method) {
			t.Errorf("%s %s: Allow = %q, want it to name %s", old, fillPattern(l.successor), allow, method)
		}
		if res, _ := f.do(t, nil, old, fillPattern(l.pattern), "", "{}"); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s still takes %s and answered %d without a credential, want 401", l.pattern, old, res.StatusCode)
		}
	}
	if changed != 8 {
		t.Errorf("%d routes changed method, want the 8 of RFC 0022", changed)
	}
	if res, out := f.do(t, nil, "GET", "/api/v1/no-such-thing", "", ""); res.StatusCode != http.StatusNotFound || out["code"] != "no_such_route" {
		t.Errorf("an unknown path = %d %v, want 404 no_such_route", res.StatusCode, out)
	}
}

// The legacy GET /api/join answers HEAD as the mux serves it, from the
// query, as it did before v1: the same status and headers as GET, and no
// body. Only v1's POST reads a body.
func TestTheLegacyJoinAnswersHEADFromItsQuery(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", everything...)
	get, _ := f.do(t, nil, "GET", "/api/join?q=hello", tok, "")
	req, err := http.NewRequest("HEAD", f.srv.URL+"/api/join?q=hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	head, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = head.Body.Close() }()
	raw, _ := io.ReadAll(head.Body)
	if get.StatusCode != http.StatusOK || head.StatusCode != get.StatusCode || len(raw) != 0 ||
		head.Header.Get("Content-Type") != get.Header.Get("Content-Type") || head.Header.Get("Deprecation") == "" {
		t.Errorf("HEAD /api/join = %d %q %q (Deprecation %q), GET = %d %q", head.StatusCode, head.Header.Get("Content-Type"), raw,
			head.Header.Get("Deprecation"), get.StatusCode, get.Header.Get("Content-Type"))
	}
}

// answerOf is a response's status and body.
func (f *fixture) answerOf(t *testing.T, method, path, tok, body string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(bytes.TrimSpace(raw)), res.Header
}

// A legacy route answers with the status and the body its successor does,
// for a sample of each family: one that only gained /v1, each kind of
// rename, each method change and each merged route.
func TestALegacyRouteAnswersAsItsSuccessor(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", everything...)
	projectsOnly := f.machine(t, "acme", "humagen:projects:read")
	runsOnly := f.machine(t, "acme", "humagen:runs:read")
	ana := f.person(t, "acme", "ana", "Ana", "humagen-operators")

	if res, _ := f.do(t, nil, "POST", "/api/v1/agents", tok, helperSpec); res.StatusCode != http.StatusCreated {
		t.Fatalf("create helper = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "POST", "/api/v1/projects", tok, `{"name":"Open","kind":"team"}`); res.StatusCode != http.StatusCreated {
		t.Fatalf("create project = %d", res.StatusCode)
	}
	_, started := f.do(t, nil, "POST", "/api/v1/sessions?view=thread", ana, `{"project":"Open","visibility":"shared","text":"hello"}`)
	thread, _ := obj(started["thread"])["id"].(string)
	if thread == "" {
		t.Fatalf("no thread was started: %v", started)
	}

	for _, c := range []struct {
		name                 string
		tok                  string
		legacy, successor    string // "METHOD path"
		body                 string
		successorBody        string // what the successor takes, when not body
		sameWhenWrittenTwice bool
	}{
		{name: "prefix only", tok: tok, legacy: "GET /api/agents", successor: "GET /api/v1/agents"},
		{name: "prefix only, an item", tok: tok, legacy: "GET /api/agents/helper/history", successor: "GET /api/v1/agents/helper/history"},
		{name: "prefix only, inbox", tok: tok, legacy: "GET /api/inbox", successor: "GET /api/v1/inbox"},
		{name: "prefix only, runs", tok: tok, legacy: "GET /api/runs", successor: "GET /api/v1/runs"},
		{name: "prefix only, knowledge", tok: tok, legacy: "GET /api/knowledge", successor: "GET /api/v1/knowledge"},
		{name: "prefix only, a missing item", tok: tok, legacy: "GET /api/agents/nobody/history", successor: "GET /api/v1/agents/nobody/history"},
		{name: "renamed under me", tok: tok, legacy: "GET /api/access/explain", successor: "GET /api/v1/me/access"},
		{name: "renamed singleton", tok: tok, legacy: "GET /api/agent-controls", successor: "GET /api/v1/agent-control"},
		{name: "renamed verb", tok: tok, legacy: "GET /api/find-help?q=billing", successor: "GET /api/v1/help-suggestions?q=billing"},
		{name: "renamed into its project", tok: tok, legacy: "GET /api/project-forks/Open", successor: "GET /api/v1/projects/Open/fork"},
		{name: "method GET to POST, the query to a body", tok: tok, legacy: "GET /api/join?q=hello", successor: "POST /api/v1/routing-previews", successorBody: `{"q":"hello"}`},
		{name: "method PUT to PATCH", tok: tok, legacy: "PUT /api/preferences", successor: "PATCH /api/v1/preferences", body: `{"display_name":"Ana"}`, sameWhenWrittenTwice: true},
		{name: "thread route under sessions", tok: ana, legacy: "GET /api/threads/" + thread + "/usage", successor: "GET /api/v1/sessions/" + thread + "/usage"},
		{name: "thread memory is memory-use", tok: ana, legacy: "GET /api/threads/" + thread + "/memory", successor: "GET /api/v1/sessions/" + thread + "/memory-use"},
		{name: "merged: the thread list", tok: ana, legacy: "GET /api/threads?project=Open", successor: "GET /api/v1/sessions?view=thread&project=Open"},
		{name: "merged: the session list", tok: ana, legacy: "GET /api/sessions", successor: "GET /api/v1/sessions"},
		{name: "merged: the root messages", tok: ana, legacy: "GET /api/messages?roots=true", successor: "GET /api/v1/sessions?view=message&roots=true"},
		{name: "merged: a thread", tok: ana, legacy: "GET /api/threads/" + thread, successor: "GET /api/v1/sessions/" + thread + "?view=thread"},
		{name: "merged: a session", tok: ana, legacy: "GET /api/sessions/" + thread, successor: "GET /api/v1/sessions/" + thread},
		{name: "merged: the hues, runs:read", tok: runsOnly, legacy: "GET /api/agent-hues?names=helper", successor: "GET /api/v1/agent-hues?names=helper"},
		{name: "merged: the hues, projects:read", tok: projectsOnly, legacy: "GET /api/project-agent-hues?names=helper", successor: "GET /api/v1/agent-hues?names=helper"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lm, lp, _ := strings.Cut(c.legacy, " ")
			sm, sp, _ := strings.Cut(c.successor, " ")
			ls, lb, lh := f.answerOf(t, lm, lp, c.tok, c.body)
			if lh.Get("Deprecation") == "" {
				t.Errorf("%s carries no Deprecation", c.legacy)
			}
			if c.sameWhenWrittenTwice {
				// The first write changed what both answer; the second of each is compared.
				ls, lb, _ = f.answerOf(t, lm, lp, c.tok, c.body)
			}
			body := c.body
			if c.successorBody != "" {
				body = c.successorBody
			}
			ss, sb, sh := f.answerOf(t, sm, sp, c.tok, body)
			if sh.Get("Deprecation") != "" {
				t.Errorf("%s carries Deprecation", c.successor)
			}
			if ls != ss || lb != sb {
				t.Errorf("%s = %d %s\n%s = %d %s", c.legacy, ls, lb, c.successor, ss, sb)
			}
		})
	}

	// The one deprecated v1 route, retired expert routing, sends all three
	// headers, on v1 and on its alias, with one deprecation link each.
	for _, path := range []string{"/api/v1/projects/Open/experts", "/api/projects/Open/experts"} {
		_, read := f.do(t, nil, "GET", path, tok, "")
		res, out := f.do(t, nil, "PUT", path, tok, fmt.Sprintf(`{"version":%v,"experts":[]}`, read["version"]))
		links := strings.Join(res.Header.Values("Link"), ", ")
		if res.StatusCode != http.StatusOK || res.Header.Get("Deprecation") != "@1792972800" || res.Header.Get("Sunset") != "Fri, 11 Jun 2027 00:00:00 GMT" ||
			strings.Count(links, `rel="deprecation"`) != 1 {
			t.Errorf("PUT %s = %d %v, Deprecation %q, Sunset %q, Link %q", path, res.StatusCode, out, res.Header.Get("Deprecation"), res.Header.Get("Sunset"), links)
		}
	}

	// The legacy skill import still refuses a body that names the skill, as
	// a field it does not know; v1 reads the name from the body.
	if res, out := f.do(t, nil, "POST", "/api/clients/x1/repositories/o/r/context/skills/s/import", tok, `{"name":"other"}`); res.StatusCode != http.StatusBadRequest || out["code"] != "invalid_json" {
		t.Errorf("a legacy skill import naming the skill in its body = %d %v, want 400 invalid_json as before", res.StatusCode, out)
	}

	// Each legacy hues route keeps the permission it checked: v1 takes either.
	if s, _, _ := f.answerOf(t, "GET", "/api/agent-hues?names=helper", projectsOnly, ""); s != http.StatusForbidden {
		t.Errorf("GET /api/agent-hues with projects:read alone = %d, want 403 as before", s)
	}
	if s, _, _ := f.answerOf(t, "GET", "/api/project-agent-hues?names=helper", runsOnly, ""); s != http.StatusForbidden {
		t.Errorf("GET /api/project-agent-hues with runs:read alone = %d, want 403 as before", s)
	}
}

// Legacy calls are counted by route, and logged at most once a minute per
// route, so production shows who still makes them.
func TestLegacyCallsAreLoggedOnceAMinutePerRoute(t *testing.T) {
	var logged bytes.Buffer
	u := &legacyUse{}
	l := legacyByPattern["GET /api/agents"]
	r, _ := http.NewRequest("GET", "/api/agents", nil)
	for range 3 {
		u.saw(slog.New(slog.NewTextHandler(&logged, nil)), nil, r, l)
	}
	if n := strings.Count(logged.String(), "httpapi: legacy route"); n != 1 {
		t.Fatalf("logged %d lines for 3 calls in a minute, want 1:\n%s", n, logged.String())
	}
	if !strings.Contains(logged.String(), "route=\"GET /api/agents\"") || !strings.Contains(logged.String(), "successor=\"GET /api/v1/agents\"") {
		t.Errorf("the line does not name the route and its successor: %s", logged.String())
	}
	if got := u.routes["GET /api/agents"].calls; got != 2 {
		t.Errorf("%d calls wait for the next line, want 2", got)
	}
}
