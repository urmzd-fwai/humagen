package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/pkg/memory"
)

// hideSide is the private sweep's fixture with what is hidden in a side
// thread: Ana starts a session in Field and shares it there, so the member
// reads and posts in it, then opens a side thread from it with helper. The
// side thread holds the marker, its run, a file it published, the alert a
// rule on Field raised for the run and the inbox message about that; the
// session it came from is the member's to read, and holds none of it.
func hideSide(t *testing.T, f *fixture, owner string) (hidden, string) {
	t.Helper()
	h := hidden{setup: seedHiddenSetup(t, f), inside: true, private: true, project: "Field", agent: "helper", rule: "slow", channel: "general"}
	want(t, f, owner, "POST", "/api/agents", helperSpec, http.StatusCreated)
	want(t, f, owner, "POST", "/api/projects", `{"name":"Field"}`, http.StatusCreated)
	want(t, f, owner, "POST", "/api/alert-rules", `{"name":"slow","kind":"slow_run","threshold":1e-9,"severity":"warning","project":"Field"}`, http.StatusCreated)
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")

	started := want(t, f, ana, "POST", "/api/sessions", `{"agent":"helper","project":"Field","text":"Open plan for everyone."}`, http.StatusCreated)
	parent := started["id"].(string)
	sessionRun(t, f, ana, parent)
	preview := want(t, f, ana, "GET", "/api/threads/"+parent+"/placement?"+url.Values{"project": {"Field"}, "channel": {"general"}}.Encode(), "", http.StatusOK)
	want(t, f, ana, "POST", "/api/threads/"+parent+"/share", `{"placement_token":"`+preview["token"].(string)+`"}`, http.StatusOK)

	side := want(t, f, ana, "POST", "/api/sessions/"+parent+"/side", `{"text":"Between us, the plan is `+marker+`."}`, http.StatusCreated)
	h.thread, h.session = side["id"].(string), side["id"].(string)
	if th := side["thread"].(map[string]any); th["visibility"] != "private" || th["session"].(map[string]any)["side"] != true {
		t.Fatalf("the side thread is %v", th)
	}
	h.run, h.sessionMessage = sessionRun(t, f, ana, h.session)
	// A note the side thread keeps, so its memory routes have one to hide.
	note, err := f.p.Memory.Add("acme", memory.ConversationOwner(h.session), "Side note "+marker, memory.Person, memory.Approved, "ana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.sessionNote = note.ID
	h.rateDown(t, f, ana)
	h.hideInThread(t, f, owner)
	return h, parent
}

// sessionRun waits for a session's first answer to end, and returns its run
// and the message that shows it.
func sessionRun(t *testing.T, f *fixture, tok, id string) (run, message string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		view := want(t, f, tok, "GET", "/api/sessions/"+id, "", http.StatusOK)
		for _, value := range view["messages"].([]any) {
			m := value.(map[string]any)
			if r, ok := m["run"].(map[string]any); ok {
				ended(t, f, tok, r["id"].(string))
				return r["id"].(string), m["id"].(string)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s has no answer", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A side thread is its starter's alone. A member of the project who reads
// and posts in the session it came from reads nothing of it (by id, in any
// list, in the session's own view, its children, forks and links), changes
// nothing of it, and their stream carries no notice or event of it.
func TestASideThreadIsHiddenFromTheSessionsOtherReaders(t *testing.T) {
	for _, part := range []string{"reads", "writes", "stream"} {
		t.Run(part, func(t *testing.T) {
			f := confined(t)
			owner := f.machine(t, "acme", everything...)
			h, parent := hideSide(t, f, owner)
			member := outsiderToken(t, f, "a non-member")
			if code, out := get(t, f, member, "/api/projects/Field"); code != http.StatusOK || !strings.Contains(out, `"role":"member"`) {
				t.Fatalf("the outsider is not a member of Field: %d %s", code, out)
			}
			switch part {
			case "reads":
				// The session it came from is the member's, and shows nothing
				// of it.
				for _, path := range []string{
					"/api/sessions/" + parent,
					"/api/sessions/" + parent + "?summary=true",
					"/api/threads/" + parent,
					"/api/threads/" + parent + "/forks",
					"/api/sessions?" + url.Values{"parent": {parent}}.Encode(),
					"/api/sessions?" + url.Values{"project": {"Field"}}.Encode(),
				} {
					code, body := get(t, f, member, path)
					if code != http.StatusOK {
						t.Fatalf("the member cannot read %s: %d %s", path, code, body)
					}
					if h.holds(body) {
						t.Errorf("%s shows the member the side thread: %s", path, body)
					}
				}
				sweepGetsOf(t, f, member, h)
			case "writes":
				sweepWrites(t, f, owner, member, h)
				// Opening a side thread of it answers as one of a session
				// that does not exist.
				code, body := send(t, f, member, "POST", "/api/sessions/"+h.session+"/side", `{"text":"let me in"}`)
				ghostCode, ghostBody := send(t, f, member, "POST", "/api/sessions/"+ghost(h.session)+"/side", `{"text":"let me in"}`)
				if code != http.StatusNotFound || code != ghostCode || strings.ReplaceAll(body, h.session, ghost(h.session)) != ghostBody {
					t.Errorf("a side thread of the hidden one = %d %s, of none %d %s", code, body, ghostCode, ghostBody)
				}
			case "stream":
				ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
				streamOf(t, f, owner, member, "acme", h, func() string {
					out := want(t, f, ana, "POST", "/api/sessions/"+h.session+"/messages", `{"text":"And the budget is `+marker+`?"}`, http.StatusCreated)
					for _, value := range out["messages"].([]any) {
						m := value.(map[string]any)
						if r, ok := m["run"].(map[string]any); ok && r["id"] != h.run {
							return r["id"].(string)
						}
					}
					t.Fatalf("the post in the side thread started nothing: %v", out)
					return ""
				})
			}
		})
	}
}

// Only what its starter posts back reaches the session, and it names
// nothing the session's other readers cannot open.
func TestASideThreadsAnswerReachesTheSessionOnlyWhenPostedBack(t *testing.T) {
	f := confined(t)
	owner := f.machine(t, "acme", everything...)
	h, parent := hideSide(t, f, owner)
	member := outsiderToken(t, f, "a non-member")
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	before := want(t, f, member, "GET", "/api/sessions/"+parent, "", http.StatusOK)
	route := "/api/v1/sessions/" + h.thread + "/bring-back"
	want(t, f, ana, "POST", route, `{"run":"`+h.run+`"}`, http.StatusForbidden)
	want(t, f, member, "POST", route, `{"run":"`+h.run+`","text":"Forward"}`, http.StatusNotFound)
	posted := want(t, f, ana, "POST", "/api/threads/"+h.thread+"/bring-back", `{"run":"`+h.run+`","text":"The price holds."}`, http.StatusCreated)
	if posted["thread"] != parent {
		t.Fatalf("posted back to %v", posted["thread"])
	}
	log := want(t, f, ana, "GET", "/api/audit?resource=conversation", "", http.StatusOK)
	found := false
	for _, row := range log["records"].([]any) {
		if row.(map[string]any)["action"] != "conversation.bring_back" {
			continue
		}
		found = true
		raw, err := json.Marshal(row)
		if err != nil || h.holds(string(raw)) || strings.Contains(string(raw), "The price holds.") {
			t.Fatal("release audit exposed private provenance or message content")
		}
	}
	if !found {
		t.Fatal("missing release audit")
	}
	after := want(t, f, member, "GET", "/api/sessions/"+parent, "", http.StatusOK)
	msgs := after["messages"].([]any)
	if len(msgs) != len(before["messages"].([]any))+1 {
		t.Fatalf("the session shows %d messages, was %d", len(msgs), len(before["messages"].([]any)))
	}
	last := msgs[len(msgs)-1].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(last, "From a side thread with helper:") || !strings.Contains(last, "The price holds.") || h.holds(last) {
		t.Fatalf("the member reads %q", last)
	}
}
