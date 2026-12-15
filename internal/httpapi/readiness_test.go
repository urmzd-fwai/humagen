package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/alerts"
)

// Any signed-in person reads whether the workspace's agents can answer, and
// why not, before anyone sends a message: an admin, a viewer, and someone
// with no role.
func TestMeSaysWhetherAgentsCanAnswer(t *testing.T) {
	f := newFixture(t)
	for _, tok := range []string{
		f.person(t, "acme", "00u-ana", "Ana", "humagen-admins"),
		f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers"),
		f.person(t, "acme", "00u-fox", "Fox"),
	} {
		ready, _ := want(t, f, tok, "GET", "/api/me", "", http.StatusOK)["ready"].(map[string]any)
		if ready["ok"] != false || ready["cause"] != platform.ReadyNoProvider {
			t.Fatalf("a workspace with no entry agent = %v", ready)
		}
	}
	// The built-in agents on providers this server allows: they can answer.
	g := newFixtureWith(t, platform.Config{ShipBuiltins: true})
	ready, _ := want(t, g, g.person(t, "acme", "00u-ana", "Ana", "humagen-viewers"), "GET", "/api/me", "", http.StatusOK)["ready"].(map[string]any)
	if ready["ok"] != true || ready["cause"] != nil {
		t.Fatalf("a workspace whose agents can answer = %v", ready)
	}
}

// Tell an Admin takes runs:read. It raises one workspace alert for the
// admins, at most once a day for each person, and a workspace whose agents
// can answer has nothing to tell.
func TestTellAdminRaisesOneWorkspaceAlert(t *testing.T) {
	f := newFixture(t)
	vic := f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers")
	fox := f.person(t, "acme", "00u-fox", "Fox")
	want(t, f, fox, "POST", "/api/me/tell-admin", "", http.StatusForbidden)
	want(t, f, "", "POST", "/api/me/tell-admin", "", http.StatusUnauthorized)
	first := want(t, f, vic, "POST", "/api/me/tell-admin", "", http.StatusOK)
	if first["cause"] != platform.ReadyNoProvider || first["at"] == nil {
		t.Fatalf("told = %v", first)
	}
	again := want(t, f, vic, "POST", "/api/me/tell-admin", "", http.StatusOK)
	if again["at"] != first["at"] {
		t.Fatalf("a second ask the same day = %v, want the first at %v", again, first["at"])
	}
	all, err := f.p.Alerts.Alerts("acme")
	if err != nil {
		t.Fatal(err)
	}
	var told []alerts.Alert
	for _, a := range all {
		if a.Kind == alerts.Workspace {
			told = append(told, a)
		}
	}
	if len(told) != 1 || told[0].Who[0] != "role:admin" || told[0].Priority != alerts.Normal || told[0].Action == "" {
		t.Fatalf("workspace alerts = %+v", told)
	}
	if others, err := f.p.Alerts.Alerts("globex"); err != nil || len(others) != 0 {
		t.Fatalf("another workspace was told: %+v %v", others, err)
	}

	g := newFixtureWith(t, platform.Config{ShipBuiltins: true})
	want(t, g, g.person(t, "acme", "00u-vic", "Vic", "humagen-viewers"), "POST", "/api/me/tell-admin", "", http.StatusConflict)
}

// Someone who signs in with no role waits, and People lists them with the
// group that would grant each role, for anyone who may read people. They are
// not in the directory, and another workspace never sees them.
func TestPeopleWaitingListsWhoSignedInWithNoRole(t *testing.T) {
	f := newFixture(t)
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	vic := f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers")
	fox := f.person(t, "acme", "00u-fox", "Fox Mulder")
	for _, tok := range []string{ana, vic} {
		out := want(t, f, tok, "GET", "/api/people?view=waiting", "", http.StatusOK)
		waiting, _ := out["waiting"].([]any)
		if len(waiting) != 1 {
			t.Fatalf("waiting = %v", out)
		}
		w := waiting[0].(map[string]any)
		if w["subject"] != "00u-fox" || w["name"] != "Fox Mulder" || w["first_seen"] == nil || w["seen_at"] == nil {
			t.Fatalf("someone waiting = %v", w)
		}
		if people, _ := out["people"].([]any); len(people) != 0 || out["next"] != nil {
			t.Fatalf("the directory's page beside them = %v", out)
		}
		groups := map[string]string{}
		for _, g := range out["grants"].([]any) {
			grant := g.(map[string]any)
			groups[grant["role"].(string)] = fmt.Sprint(grant["groups"])
		}
		if groups["admin"] != "[humagen-admins]" || groups["viewer"] != "[humagen-viewers]" || groups["manager"] != "[]" {
			t.Fatalf("grants = %v", groups)
		}
	}
	// They are not in the directory.
	for _, p := range want(t, f, ana, "GET", "/api/people", "", http.StatusOK)["people"].([]any) {
		if p.(map[string]any)["subject"] == "00u-fox" {
			t.Fatalf("someone with no role is in the directory: %v", p)
		}
	}
	want(t, f, fox, "GET", "/api/people?view=waiting", "", http.StatusForbidden)
	want(t, f, ana, "GET", "/api/people?view=everyone", "", http.StatusBadRequest)
	globex := f.person(t, "globex", "00u-gus", "Gus", "humagen-admins")
	if out := want(t, f, globex, "GET", "/api/people?view=waiting", "", http.StatusOK); len(out["waiting"].([]any)) != 0 {
		t.Fatalf("another workspace's people waiting: %v", out)
	}
	// Granted a role, they leave the list.
	f.person(t, "acme", "00u-fox", "Fox Mulder", "humagen-viewers")
	if out := want(t, f, ana, "GET", "/api/people?view=waiting", "", http.StatusOK); len(out["waiting"].([]any)) != 0 {
		t.Fatalf("someone holding a role still waits: %v", out)
	}
}

// People waiting are paged, newest first, with how many wait in all and a
// cursor that names nobody.
func TestPeopleWaitingArePaged(t *testing.T) {
	f := newFixture(t)
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	for _, who := range []string{"00u-fox", "00u-dana", "00u-walt"} {
		f.person(t, "acme", who, who)
	}
	first := want(t, f, ana, "GET", "/api/people?view=waiting&limit=2", "", http.StatusOK)
	next, _ := first["next"].(string)
	if page := first["waiting"].([]any); len(page) != 2 || first["total"] != float64(3) || next == "" || strings.Contains(next, "00u") {
		t.Fatalf("the first page = %v", first)
	}
	second := want(t, f, ana, "GET", "/api/people?view=waiting&limit=2&before="+url.QueryEscape(next), "", http.StatusOK)
	if page := second["waiting"].([]any); len(page) != 1 || second["next"] != nil || second["total"] != float64(3) {
		t.Fatalf("the second page = %v", second)
	}
	seen := map[any]bool{}
	for _, out := range []map[string]any{first, second} {
		for _, w := range out["waiting"].([]any) {
			seen[w.(map[string]any)["subject"]] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("two pages listed %v", seen)
	}
	want(t, f, ana, "GET", "/api/people?view=waiting&before=00u-fox", "", http.StatusBadRequest)
	want(t, f, ana, "GET", "/api/people?view=waiting&limit=0", "", http.StatusBadRequest)
}

// The browser's zone is saved at first sign-in only while the person has
// set none, and a zone they chose is never replaced.
func TestTheBrowsersZoneIsSavedOnceAtFirstSignIn(t *testing.T) {
	f := newFixture(t)
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-viewers")
	body := func(zone string) string {
		return `{"display_name":"","theme":"system","accent":"workspace","browser_timezone":"` + zone + `"}`
	}
	before := want(t, f, ana, "GET", "/api/preferences", "", http.StatusOK)
	if before["timezone_set"] != nil {
		t.Fatalf("a new person's zone reads as set: %v", before)
	}
	got := want(t, f, ana, "PUT", "/api/preferences", body("America/Vancouver"), http.StatusOK)
	if got["personal"].(map[string]any)["timezone"] != "America/Vancouver" || got["timezone_set"] != true {
		t.Fatalf("first sign-in = %v", got)
	}
	got = want(t, f, ana, "PUT", "/api/preferences", body("Europe/Paris"), http.StatusOK)
	if got["personal"].(map[string]any)["timezone"] != "America/Vancouver" {
		t.Fatalf("a second browser replaced the zone: %v", got)
	}
	// A zone that is not one changes nothing at all.
	vic := f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers")
	want(t, f, vic, "PUT", "/api/preferences", `{"display_name":"Vic","theme":"dark","accent":"workspace","browser_timezone":"Mars/Olympus"}`, http.StatusBadRequest)
	if got := want(t, f, vic, "GET", "/api/preferences", "", http.StatusOK); got["timezone_set"] != nil || got["display_name"] != "" {
		t.Fatalf("a refused zone saved something: %v", got)
	}
	// A new person starts on the notification defaults.
	notify := want(t, f, vic, "GET", "/api/preferences", "", http.StatusOK)["personal"].(map[string]any)["notifications"].(map[string]any)
	if notify["urgent"] != "immediate" || notify["normal"] != "digest" || notify["approval"] != "immediate" || notify["clarification"] != "immediate" || notify["low"] != nil {
		t.Fatalf("defaults = %v", notify)
	}
}

// The model keys the server gives a workspace are listed to whoever manages
// its providers, by name only, and one may be named as a provider's key.
func TestModelProvidersListTheModelKeysTheWorkspaceMayName(t *testing.T) {
	f := newFixtureWith(t, platform.Config{
		Env: func(name string) (string, bool) {
			if name == "ANTHROPIC_API_KEY" {
				return "sk-from-env", true
			}
			return "", false
		},
		SecretRefs: map[string][]string{"acme": {"ANTHROPIC_API_KEY"}},
	})
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	out := want(t, f, ana, "GET", "/api/model-providers", "", http.StatusOK)
	if fmt.Sprint(out["key_refs"]) != "[env:ANTHROPIC_API_KEY]" {
		t.Fatalf("key_refs = %v", out["key_refs"])
	}
	vic := f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers")
	if out := want(t, f, vic, "GET", "/api/model-providers", "", http.StatusOK); out["key_refs"] != nil {
		t.Fatalf("a viewer reads the key names: %v", out["key_refs"])
	}
	globex := f.person(t, "globex", "00u-gus", "Gus", "humagen-admins")
	if out := want(t, f, globex, "GET", "/api/model-providers", "", http.StatusOK); fmt.Sprint(out["key_refs"]) != "[]" {
		t.Fatalf("a workspace given nothing = %v", out["key_refs"])
	}
	m := want(t, f, ana, "PUT", "/api/model-providers/anthropic", `{"kind":"anthropic","key_ref":"env:ANTHROPIC_API_KEY"}`, http.StatusOK)
	if m["key_ref"] != "env:ANTHROPIC_API_KEY" {
		t.Fatalf("provider = %v", m)
	}
	want(t, f, globex, "PUT", "/api/model-providers/anthropic", `{"kind":"anthropic","key_ref":"env:ANTHROPIC_API_KEY"}`, http.StatusBadRequest)
}

// exerciseReadinessContract checks readiness, Tell an Admin, the people
// waiting and the browser's zone against the contract, recording what it saw
// with c's: on c's own workspace, whose agents answer, and on a second
// deployment with no entry agent, whose agents cannot.
func exerciseReadinessContract(t *testing.T, c *contract) {
	t.Helper()
	// A name nobody else in c's workspace goes by: a handle is the first
	// person's to take.
	viewer := c.f.person(t, "acme", "00u-ready-rita", "Rita Ready", "humagen-viewers")
	c.call(viewer, "POST", "/api/v1/me/tell-admin", "/api/v1/me/tell-admin", "", http.StatusConflict)
	f := newFixture(t)
	on := &contract{t: t, f: f, spec: c.spec, seen: c.seen}
	admin := f.person(t, "acme", "00u-ready-ana", "Ana", "humagen-admins")
	vic := f.person(t, "acme", "00u-ready-vic", "Vic", "humagen-viewers")
	f.person(t, "acme", "00u-ready-fox", "Fox")
	if me := on.call(vic, "GET", "/api/me", "/api/me", "", http.StatusOK); !strings.Contains(string(me.raw), `"ready":{"ok":false,"cause":"no_provider"}`) {
		t.Fatalf("me = %s", me.raw)
	}
	on.call(vic, "POST", "/api/me/tell-admin", "/api/me/tell-admin", "", http.StatusOK)
	on.call(admin, "GET", "/api/people", "/api/people?view=waiting", "", http.StatusOK)
	on.call(admin, "GET", "/api/people", "/api/people?view=everyone", "", http.StatusBadRequest)
	on.call(vic, "PUT", "/api/preferences", "/api/preferences", `{"display_name":"","theme":"system","accent":"workspace","browser_timezone":"America/Vancouver"}`, http.StatusOK)
}
