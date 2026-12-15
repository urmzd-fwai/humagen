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
	const (
		path   = "/api/v1/me/app-state"
		list   = path + "?scope=T0ONE&kind=streams"
		record = list + "&key=C1:1.1"
		put    = `{"scope":"T0ONE","kind":"streams","key":"C1:1.1","value":{"channel":"C1","ts":"1.1"}}`
	)

	if res, body := f.do(t, nil, "PUT", path, app, put); res.StatusCode != http.StatusOK || body["key"] != "C1:1.1" {
		t.Fatalf("PUT = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "GET", list, app, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != 1 {
		t.Fatalf("the app reads %d %v", res.StatusCode, body)
	}
	for name, tok := range map[string]string{"another program": other, "another workspace": elsewhere} {
		if res, body := f.do(t, nil, "GET", list, tok, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != 0 {
			t.Errorf("%s reads %d %v", name, res.StatusCode, body)
		}
		if res, _ := f.do(t, nil, "DELETE", record, tok, ""); res.StatusCode != http.StatusNoContent {
			t.Errorf("%s's delete = %d", name, res.StatusCode)
		}
		// Its own put under the same names is its own record, beside the
		// app's, and reaches none of the app's.
		if res, _ := f.do(t, nil, "PUT", path, tok, `{"scope":"T0ONE","kind":"streams","key":"C1:1.1","value":"theirs"}`); res.StatusCode != http.StatusOK {
			t.Errorf("%s's own put = %d", name, res.StatusCode)
		}
	}
	if _, body := f.do(t, nil, "GET", list, app, ""); len(sliceOf(body["records"])) != 1 || strings.Contains(fmt.Sprint(body), "theirs") {
		t.Fatalf("another's delete or put reached the app's record: %v", body)
	}

	// Reading takes runs:read, keeping takes runs:write, and a person keeps none.
	reader := f.machineAs(t, "slack-app:T0ONE", "acme", "humagen:runs:read")
	if res, _ := f.do(t, nil, "GET", list, reader, ""); res.StatusCode != http.StatusOK {
		t.Errorf("a reader's list = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "PUT", path, reader, `{"scope":"T0ONE","kind":"streams","key":"C1:1.2","value":1}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("a put without runs:write = %d", res.StatusCode)
	}
	if res, _ := f.do(t, nil, "DELETE", record, reader, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("a delete without runs:write = %d", res.StatusCode)
	}
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	for method, target := range map[string]string{"GET": list, "PUT": path, "DELETE": record} {
		if res, _ := f.do(t, nil, method, target, ana, put); res.StatusCode != http.StatusForbidden {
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
	const path = "/api/v1/me/app-state"
	if res, body := f.do(t, nil, "PUT", path, app, `{"scope":"T0ONE","kind":"runs","key":"one-more","value":{}}`); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("a record past the cap = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "PUT", path, app, `{"scope":"T0ONE","kind":"runs","key":"r0000","value":{"again":true}}`); res.StatusCode != http.StatusOK {
		t.Fatalf("a held key in a full group = %d %v", res.StatusCode, body)
	}
	if res, body := f.do(t, nil, "GET", path+"?scope=T0ONE&kind=runs", app, ""); res.StatusCode != http.StatusOK || len(sliceOf(body["records"])) != appstate.MaxPerKind {
		t.Fatalf("the full group lists %d records: %d", len(sliceOf(body["records"])), res.StatusCode)
	}
	big := `{"scope":"T0ONE","kind":"runs","key":"a:b","value":"` + strings.Repeat("a", appstate.MaxValue) + `"}`
	for _, c := range []struct{ method, path, body string }{
		{"PUT", path, big},
		{"PUT", path, `{"scope":"T0/ONE","kind":"runs","key":"k","value":1}`},
		{"PUT", path, `{"scope":"T0ONE","kind":"Runs","key":"k","value":1}`},
		{"PUT", path, `{"scope":"T0ONE","kind":"runs","key":"k"}`},
		{"PUT", path, `{"kind":"runs","key":"k","value":1}`},
		{"GET", path + "?scope=" + strings.Repeat("T", 65) + "&kind=runs", ""},
		{"GET", path + "?kind=runs", ""},
		{"DELETE", path + "?scope=T0ONE&kind=runs", ""},
	} {
		res, body := f.do(t, nil, c.method, c.path, app, c.body)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s = %d %v", c.method, c.path, res.StatusCode, body)
		}
	}
}
