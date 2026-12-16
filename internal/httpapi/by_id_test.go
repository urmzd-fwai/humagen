package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// ids of a list's rows.
func rowIDs(v any) []string {
	var out []string
	rows, _ := v.([]any)
	for _, r := range rows {
		if id, _ := obj(r)["id"].(string); id != "" {
			out = append(out, id)
		}
	}
	return out
}

// A list read with id answers only the records named that the caller may
// read, from their own workspace, and refuses a request it cannot answer
// as a read of those records alone.
func TestAListReadsOnlyTheRecordsItNames(t *testing.T) {
	f := newFixture(t)
	tok := f.machine(t, "acme", everything...)
	ana := f.person(t, "acme", "ana", "Ana", "humagen-operators")
	other := f.machine(t, "globex", everything...)
	if res, _ := f.do(t, nil, "POST", "/api/v1/agents", tok, helperSpec); res.StatusCode != http.StatusCreated {
		t.Fatalf("create helper = %d", res.StatusCode)
	}
	res, started := f.do(t, nil, "POST", "/api/v1/sessions", ana, `{"agent":"helper","project":"~","text":"hello"}`)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("start a session = %d %v", res.StatusCode, started)
	}
	session, _ := started["id"].(string)
	var run string
	for _, m := range started["messages"].([]any) {
		if r, ok := obj(m)["run"].(map[string]any); ok {
			run, _ = r["id"].(string)
		}
	}
	if session == "" || run == "" {
		t.Fatalf("no session or run was started: %v", started)
	}

	for _, c := range []struct {
		name, path, field string
		tok               string
		want              []string
	}{
		{"runs", "/api/v1/runs?id=missing&id=" + run, "runs", ana, []string{run}},
		{"sessions", "/api/v1/sessions?roots=true&mine=true&id=missing&id=" + session, "sessions", ana, []string{session}},
		{"another person's own sessions", "/api/v1/sessions?mine=true&id=" + session, "sessions", tok, nil},
		{"conversations", "/api/v1/sessions?view=thread&id=" + session + "&id=" + session, "threads", ana, []string{session}},
		{"another workspace's runs", "/api/v1/runs?id=" + run, "runs", other, nil},
		{"another workspace's sessions", "/api/v1/sessions?id=" + session, "sessions", other, nil},
		{"another workspace's conversations", "/api/v1/sessions?view=thread&id=" + session, "threads", other, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, body := f.do(t, nil, "GET", c.path, c.tok, "")
			if res.StatusCode != http.StatusOK {
				t.Fatalf("%s = %d %v", c.path, res.StatusCode, body)
			}
			got := rowIDs(body[c.field])
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("%s listed %v, want %v", c.path, got, c.want)
			}
		})
	}

	many := strings.Repeat("id=x&", 51)
	for _, path := range []string{
		"/api/v1/runs?" + many,
		"/api/v1/runs?id=",
		"/api/v1/runs?id=" + strings.Repeat("x", 201),
		"/api/v1/sessions?" + many,
		"/api/v1/sessions?include_shared=true",
		"/api/v1/sessions?mine=true&include_shared=true",
		"/api/v1/sessions?roots=true&mine=true&include_shared=invalid",
		"/api/v1/sessions?id=" + session + "&after=abc",
		"/api/v1/sessions?id=" + session + "&limit=5",
		"/api/v1/sessions?view=thread&id=" + session + "&limit=5",
		"/api/v1/sessions?view=thread&id=" + session + "&origin=api",
	} {
		if res, body := f.do(t, nil, "GET", path, ana, ""); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s = %d %v, want 400", path, res.StatusCode, body)
		}
	}
}
