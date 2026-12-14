package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/appstate"
)

// A program's app state is its own: another program in its workspace and
// the same subject in another workspace read none of it and remove none of
// it, and a person keeps none.
func TestAProgramsAppStateIsItsOwn(t *testing.T) {
	f := newFixture(t)
	app := f.machineAs(t, "slack-app:T0ONE", "acme", "humagen:runs:read", "humagen:runs:write")
	other := f.machineAs(t, "slack-app:T0TWO", "acme", "humagen:runs:read", "humagen:runs:write")
	elsewhere := f.machineAs(t, "slack-app:T0ONE", "globex", "humagen:runs:read", "humagen:runs:write")
	const path = "/api/v1/me/app-state/T0ONE/streams"

	if res, body := f.do(t, nil, "PUT", path+"/C1:1.1", app, `{"value":{"channel":"C1","ts":"1.1"}}`); res.StatusCode != http.StatusOK || body["key"] != "C1:1.1" {
		t.Fatalf("PUT = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "GET", path, app, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != 1 {
		t.Fatalf("the app reads %d %v", res.StatusCode, body)
	}
	for name, tok := range map[string]string{"another program": other, "another workspace": elsewhere} {
		if res, body := f.do(t, nil, "GET", path, tok, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != 0 {
			t.Errorf("%s reads %d %v", name, res.StatusCode, body)
		}
		if res, _ := f.do(t, nil, "DELETE", path+"/C1:1.1", tok, ""); res.StatusCode != http.StatusNoContent {
			t.Errorf("%s's delete = %d", name, res.StatusCode)
		}
	}
	if _, body := f.do(t, nil, "GET", path, app, ""); len(sliceOf(body["records"])) != 1 {
		t.Fatalf("another's delete removed the app's record: %v", body)
	}

	// Reading takes runs:read, keeping takes runs:write, and a person keeps none.
	reader := f.machineAs(t, "slack-app:T0ONE", "acme", "humagen:runs:read")
	if res, _ := f.do(t, nil, "GET", path, reader, ""); res.StatusCode != http.StatusOK {
		t.Errorf("a reader's list = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "PUT", path+"/C1:1.2", reader, `{"value":1}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("a put without runs:write = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "DELETE", path+"/C1:1.1", reader, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("a delete without runs:write = %d", res.StatusCode)
	}
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		target := path
		if method != "GET" {
			target += "/C1:1.1"
		}
		if res, _ := f.do(t, nil, method, target, ana, `{"value":1}`); res.StatusCode != http.StatusForbidden {
			t.Errorf("a person's %s = %d", method, res.StatusCode)
		}
	}
}

// A group holds at most appstate.MaxPerKind records, of at most
// appstate.MaxValue bytes each, under names it checks.
func TestAProgramsAppStateIsBounded(t *testing.T) {
	f := newFixture(t)
	app := f.machineAs(t, "slack-app:T0ONE", "acme", "humagen:runs:read", "humagen:runs:write")
	// Filled through the store, as the routes would, to keep the test short.
	g := appstate.Group{Tenant: "acme", Owner: "slack-app:T0ONE", Scope: "T0ONE", Kind: "runs"}
	for i := range appstate.MaxPerKind {
		if _, err := f.p.AppState.Put(t.Context(), g, fmt.Sprintf("r%04d", i), []byte(`{}`), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/me/app-state/T0ONE/runs"
	if res, body := f.do(t, nil, "PUT", path+"/one-more", app, `{"value":{}}`); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("a record past the cap = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "PUT", path+"/r0000", app, `{"value":{"again":true}}`); res.StatusCode != http.StatusOK {
		t.Fatalf("a held key in a full group = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "GET", path, app, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != appstate.MaxPerKind {
		t.Fatalf("the full group lists %d records: %d", len(sliceOf(body["records"])), res.StatusCode)
	}
	big := `{"value":"` + strings.Repeat("a", appstate.MaxValue) + `"}`
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/api/v1/me/app-state/T0ONE/runs/a:b", big},
		{"PUT", "/api/v1/me/app-state/T0%2FONE/runs/k", `{"value":1}`},
		{"PUT", "/api/v1/me/app-state/T0ONE/Runs/k", `{"value":1}`},
		{"PUT", "/api/v1/me/app-state/T0ONE/runs/k", `{}`},
		{"GET", "/api/v1/me/app-state/" + strings.Repeat("T", 65) + "/runs", ""},
	} {
		res, body := f.do(t, nil, c.method, c.path, app, c.body)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s = %d %v", c.method, c.path, res.StatusCode, body)
		}
	}
}
