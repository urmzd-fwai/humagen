package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// request is what the fake API saw of one request.
type request struct {
	Method, Path, Query, Auth, ContentType string
	Body                                   map[string]any
}

// fakeAPI answers each route with a fixed status and body, and records the
// requests it saw.
type fakeAPI struct {
	t       *testing.T
	mu      sync.Mutex
	seen    []request
	answers map[string]answer
}

type answer struct {
	status int
	body   string
}

func newFakeAPI(t *testing.T, answers map[string]answer) (*fakeAPI, *Client) {
	t.Helper()
	f := &fakeAPI{t: t, answers: answers}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	got := request{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), ContentType: r.Header.Get("Content-Type")}
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		if err := json.Unmarshal(data, &got.Body); err != nil {
			f.t.Errorf("%s %s: body %q is not a JSON object", r.Method, r.URL, data)
		}
	}
	f.mu.Lock()
	f.seen = append(f.seen, got)
	f.mu.Unlock()
	a, ok := f.answers[r.Method+" "+got.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, a.body)
}

// last is the last request the fake API saw.
func (f *fakeAPI) last() request {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) == 0 {
		f.t.Fatal("no request was sent")
	}
	return f.seen[len(f.seen)-1]
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen)
}

const viewJSON = `{"id":"s_1","agent":"helper","parent":"console://","project":"~","title":"Check","status":"running",
	"updated_at":"2026-12-01T10:00:00Z","conversation":{"id":"s_1","title":"Check","named":false,"origin":"api","channel":"general",
	"agents":["helper"],"people":["ana"],"turns":1,"branches":0,"active":1,"waiting":1,"failed":0,"created_at":"2026-12-01T10:00:00Z",
	"updated_at":"2026-12-01T10:00:00Z","visibility":"private","messages":1,"waiting_on_you":true},
	"thread":{"id":"s_1","project":"~","channel":"general","visibility":"private","participants":[],"version":1,
	"approval":{"mode":"auto","by":"ana","at":"2026-12-01T10:00:00Z"},"created_by":"ana","created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"},
	"messages":[{"id":"r_1","session":"s_1","author":{"kind":"agent","name":"helper"},"status":"parked","parts":[{"type":"text","text":"May I?"}],
	"at":"2026-12-01T10:00:00Z","run":{"citations":null,"id":"r_1","tag_id":"t","tenant":"acme","agent":"helper","rev":1,"origin":"api","text":"Check",
	"root":"r_1","depth":0,"thread":"s_1","lease":0,"granted":0,"spent":0,"calls":1,"status":"parked",
	"question":{"id":"q_1","kind":"approval","prompt":"Write a.md?","tool":{"name":"file_write","call_id":"c1","arguments":{"path":"a.md"}}},
	"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T10:00:00Z"},
	"ask":{"question":"q_1","yours":true,"for":"anyone"}}],
	"children":[],"links":[],"people":[],"cursor":"c_1"}`

func TestEveryMethodSendsItsRequestAndReadsItsAnswer(t *testing.T) {
	f, c := newFakeAPI(t, map[string]answer{
		"GET /api/v1/me": {200, `{"principal":{"subject":"ana","tenant":"acme","kind":"user","roles":["admin"]},"permissions":["runs:read"],
			"first_admin":false,"handle":"ana","email_notifications_available":true,"ready":{"ok":false,"cause":"no_provider"},"personal_project":"ana"}`},
		"GET /api/v1/agents": {200, `{"agents":[{"customized":false,"update_available":false,"spec":{"name":"helper","model":"m","provider":"p","system_prompt":"Help.","tools":["file_write"]},
			"rev":2,"hash":"h","created_at":"2026-12-01T10:00:00Z","created_by":"ana","created_by_name":"Ana"},
			{"customized":false,"update_available":false,"spec":{"name":"approver","model":"m","provider":"p","system_prompt":"Approve."},"rev":1,"hash":"h2","created_at":"2026-12-01T10:00:00Z","created_by":""}],
			"builtin":["approver"],"homes":{"helper":"team"},"enabled_in":{"helper":["~","team"]},"hues":{"helper":210.5,"approver":30},
			"looks":{"helper":{"display_name":"Hal","image_url":"/x.png"}},"protected":["approver"],"jobs":{"helper":"custom","approver":"approver"}}`},
		"GET /api/v1/agent-hues":                     {200, `{"hues":{"helper":210.5},"looks":{"helper":{"character":"robot","starters":[{"title":"Check","prompt":"Check it"}]}}}`},
		"GET /api/v1/sessions/options":               {200, `{"images":[{"id":"default","name":"Default","ref":"r","status":"ready","warm":false,"default":true}],"imageRegistries":[],"sandbox":"docker/runsc","isolated":true,"terminal":false,"repos":["o/r"]}`},
		"GET /api/v1/sessions":                       {200, `{"sessions":[{"id":"s_1","agent":"helper","parent":"console://","project":"~","title":"Check","status":"idle","updated_at":"2026-12-01T10:00:00Z","conversation":{"id":"s_1","waiting_on_you":false}}],"next":"n_2"}`},
		"POST /api/v1/sessions":                      {201, viewJSON},
		"GET /api/v1/sessions/s_1":                   {200, viewJSON},
		"POST /api/v1/sessions/s_1/messages":         {201, viewJSON},
		"POST /api/v1/sessions/s_1/stop":             {204, ``},
		"POST /api/v1/sessions/s_1/handoff":          {200, viewJSON},
		"POST /api/v1/runs/r_1/questions/q_1/answer": {200, `{"id":"m_1"}`},
		"PUT /api/v1/sessions/s_1/approval":          {200, `{"id":"s_1"}`},
	})
	ctx := t.Context()
	check := func(method, path, query string, body map[string]any) {
		t.Helper()
		got := f.last()
		if got.Method != method || got.Path != path || got.Query != query || got.Auth != "Bearer tok" {
			t.Fatalf("sent %s %s?%s (%s), want %s %s?%s with the credential", got.Method, got.Path, got.Query, got.Auth, method, path, query)
		}
		if (body == nil) != (got.ContentType == "") || body != nil && got.ContentType != "application/json" {
			t.Fatalf("%s %s: content type %q", method, path, got.ContentType)
		}
		if !reflect.DeepEqual(got.Body, body) {
			t.Fatalf("%s %s: body %v, want %v", method, path, got.Body, body)
		}
	}

	me, err := c.Me(ctx)
	if err != nil || me.Principal.Subject != "ana" || me.Handle != "ana" || me.Ready.Cause != "no_provider" || !me.EmailNotificationsAvailable || me.PersonalProject != "ana" {
		t.Fatalf("Me = %+v, %v", me, err)
	}
	check("GET", "/api/v1/me", "", nil)

	agents, err := c.Agents(ctx)
	if err != nil || len(agents) != 2 {
		t.Fatalf("Agents = %+v, %v", agents, err)
	}
	if h := agents[0]; h.Spec.Name != "helper" || h.Rev != 2 || h.CreatedByName != "Ana" || h.Job != "custom" || h.Home != "team" ||
		!reflect.DeepEqual(h.EnabledIn, []string{"~", "team"}) || h.Hue != 210.5 || h.Look == nil || h.Look.DisplayName != "Hal" || h.Builtin || h.Protected {
		t.Fatalf("helper = %+v", h)
	}
	if a := agents[1]; !a.Builtin || !a.Protected || a.Job != "approver" || a.Look != nil || a.Hue != 30 {
		t.Fatalf("approver = %+v", a)
	}
	check("GET", "/api/v1/agents", "", nil)

	marks, err := c.AgentMarks(ctx, "helper", "ghost")
	if err != nil || marks.Hues["helper"] != 210.5 || marks.Looks["helper"].Starters[0].Prompt != "Check it" {
		t.Fatalf("AgentMarks = %+v, %v", marks, err)
	}
	check("GET", "/api/v1/agent-hues", "names=helper%2Cghost", nil)

	opts, err := c.SessionOptions(ctx)
	if err != nil || len(opts.Images) != 1 || !opts.Images[0].Default || opts.Sandbox != "docker/runsc" || !opts.Isolated || opts.Repos[0] != "o/r" {
		t.Fatalf("SessionOptions = %+v, %v", opts, err)
	}
	check("GET", "/api/v1/sessions/options", "", nil)

	page, err := c.Sessions(ctx, SessionQuery{})
	if err != nil || len(page.Sessions) != 1 || page.Next != "n_2" || page.Sessions[0].Status != "idle" {
		t.Fatalf("Sessions = %+v, %v", page, err)
	}
	check("GET", "/api/v1/sessions", "", nil)
	if _, err := c.Sessions(ctx, SessionQuery{Roots: true, Mine: true, Status: "waiting", Agent: "helper", Project: "team", Parent: "s_0", After: "n_2", Limit: 20}); err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(f.last().Query)
	if want := (url.Values{"roots": {"true"}, "mine": {"true"}, "status": {"waiting"}, "agent": {"helper"}, "project": {"team"}, "parent": {"s_0"}, "after": {"n_2"}, "limit": {"20"}}); !reflect.DeepEqual(q, want) {
		t.Fatalf("Sessions query = %v, want %v", q, want)
	}

	view, err := c.CreateSession(ctx, SessionInput{Text: "Check", Agent: "helper", Project: "~", Repos: []string{"o/r"}})
	if err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/sessions", "", map[string]any{"text": "Check", "agent": "helper", "project": "~", "repos": []any{"o/r"}})
	if view.ID != "s_1" || view.Conversation.Waiting != 1 || view.Thread.Approval.Mode != "auto" || view.Cursor != "c_1" {
		t.Fatalf("view = %+v", view)
	}
	run := view.Messages[0].Run
	if run == nil || run.Status != "parked" || len(run.Waits()) != 1 || run.Waits()[0].Tool.Name != "file_write" || view.Messages[0].Ask.Question != "q_1" {
		t.Fatalf("run = %+v", run)
	}

	if _, err := c.Session(ctx, "s_1", SessionRead{}); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/v1/sessions/s_1", "", nil)
	if _, err := c.Session(ctx, "s_1", SessionRead{Since: "c 1", Before: "b"}); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/v1/sessions/s_1", "before=b&since=c+1", nil)

	if _, err := c.Send(ctx, "s_1", MessageInput{Text: "Yes", Agent: "helper", Fresh: true, Label: "second", Answers: &AnswerRef{Run: "r_1", Question: "q_1"}, Uploads: []Upload{{Name: "a.txt", Data: []byte("hi")}}}); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/sessions/s_1/messages", "", map[string]any{"text": "Yes", "agent": "helper", "fresh": true, "label": "second",
		"answers": map[string]any{"run": "r_1", "question": "q_1"}, "uploads": []any{map[string]any{"name": "a.txt", "data": "aGk="}}})

	if err := c.Stop(ctx, "s_1", true); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/sessions/s_1/stop", "", map[string]any{"children": true})
	if err := c.Stop(ctx, "s_1", false); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/sessions/s_1/stop", "", map[string]any{"children": false})

	if v, err := c.Handoff(ctx, "s_1", "scribe"); err != nil || v.ID != "s_1" {
		t.Fatal(v.ID, err)
	}
	check("POST", "/api/v1/sessions/s_1/handoff", "", map[string]any{"agent": "scribe"})

	if err := c.Answer(ctx, "r_1", "q_1", Answer{Action: "approve", Note: "ok", Arguments: json.RawMessage(`{"path":"b.md"}`)}); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/runs/r_1/questions/q_1/answer", "", map[string]any{"action": "approve", "note": "ok", "arguments": map[string]any{"path": "b.md"}})
	if err := c.Answer(ctx, "r_1", "q_1", Answer{Action: "choose", Choice: "red"}); err != nil {
		t.Fatal(err)
	}
	check("POST", "/api/v1/runs/r_1/questions/q_1/answer", "", map[string]any{"action": "choose", "choice": "red"})

	if err := c.SetApproval(ctx, "s_1", "auto"); err != nil {
		t.Fatal(err)
	}
	check("PUT", "/api/v1/sessions/s_1/approval", "", map[string]any{"mode": "auto"})
}

func TestRefusalsAreSignInOrAStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A session's stream is refused as the session is.
		switch strings.TrimSuffix(r.URL.Path, "/stream") {
		case "/api/v1/sessions/gone":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"not found"}`)
		case "/api/v1/sessions/expired":
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/v1/sessions/proxied":
			http.Redirect(w, r, "https://sso.example.com/login?state=secret", http.StatusFound)
		case "/api/v1/sessions/garbled":
			_, _ = io.WriteString(w, `{"id":`)
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Session(t.Context(), "gone", SessionRead{})
	var status *StatusError
	if !errors.As(err, &status) || status.Code != 404 || !strings.Contains(err.Error(), "404 Not Found: not found") {
		t.Fatalf("a missing session = %v", err)
	}
	if _, err := c.Session(t.Context(), "expired", SessionRead{}); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("a 401 = %v", err)
	}
	_, err = c.Session(t.Context(), "proxied", SessionRead{})
	if !errors.Is(err, ErrSignInRequired) || !strings.Contains(err.Error(), "sso.example.com") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a redirect = %v", err)
	}
	if _, err := c.Session(t.Context(), "garbled", SessionRead{}); err == nil || !strings.Contains(err.Error(), "not the expected JSON") {
		t.Fatalf("a garbled answer = %v", err)
	}
	if _, err := c.Watch(t.Context(), "expired", ""); !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("a stream's 401 = %v", err)
	}
	if _, err := c.Watch(t.Context(), "gone", ""); !errors.As(err, &status) || status.Code != 404 {
		t.Fatalf("a missing session's stream = %v", err)
	}
	// An answer that is no event stream, such as a sign-in page, is refused.
	if _, err := c.Watch(t.Context(), "garbled", ""); err == nil || !strings.Contains(err.Error(), "not an event stream") {
		t.Fatalf("a stream that is JSON = %v", err)
	}
}

func TestBadIDsAndNamesAreRefusedBeforeAnyRequest(t *testing.T) {
	f, c := newFakeAPI(t, nil)
	ctx := t.Context()
	for _, id := range []string{"", ".", "..", "a/b", `a\b`} {
		calls := []func() error{
			func() error { _, err := c.Session(ctx, id, SessionRead{}); return err },
			func() error { _, err := c.Send(ctx, id, MessageInput{Text: "x"}); return err },
			func() error { _, err := c.Watch(ctx, id, ""); return err },
			func() error { return c.Stop(ctx, id, false) },
			func() error { _, err := c.Handoff(ctx, id, "a"); return err },
			func() error { return c.Answer(ctx, id, "q", Answer{Action: "approve"}) },
			func() error { return c.Answer(ctx, "r", id, Answer{Action: "approve"}) },
			func() error { return c.SetApproval(ctx, id, "ask") },
		}
		for i, call := range calls {
			if err := call(); err == nil || !strings.Contains(err.Error(), "invalid") {
				t.Errorf("call %d with id %q = %v, want refused", i, id, err)
			}
		}
	}
	if _, err := c.Watch(ctx, "s_1", "a\nb"); err == nil {
		t.Error("a last event ID with a newline was sent")
	}
	if _, err := c.AgentMarks(ctx, "a,b"); err == nil {
		t.Error("an agent name with a comma was sent")
	}
	if marks, err := c.AgentMarks(ctx); err != nil || marks.Hues == nil || marks.Looks == nil {
		t.Errorf("no names = %+v, %v", marks, err)
	}
	if n := f.count(); n != 0 {
		t.Fatalf("%d requests were sent", n)
	}
}

func TestAnIDIsOnePathSegment(t *testing.T) {
	f, c := newFakeAPI(t, nil)
	_, _ = c.Session(t.Context(), "s 1?x#y", SessionRead{})
	if got := f.last().Path; got != "/api/v1/sessions/s%201%3Fx%23y" {
		t.Fatalf("path = %s", got)
	}
	if got := f.last().Query; got != "" {
		t.Fatalf("query = %s", got)
	}
}
