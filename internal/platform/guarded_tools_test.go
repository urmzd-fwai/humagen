package platform_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	github "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/dataguard"
	"github.com/urmzd/humagen/internal/guardtest"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/runs"
)

// sentRequest is the part of an Anthropic request these tests read.
type sentRequest struct {
	Tools []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"tools"`
	Messages []struct {
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
}

func readRequest(t *testing.T, doc string) sentRequest {
	t.Helper()
	var r sentRequest
	if err := json.Unmarshal([]byte(doc), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r sentRequest) toolNames() []string {
	var names []string
	for _, tl := range r.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// description is what the request tells the model a tool does.
func (r sentRequest) description(tool string) string {
	for _, tl := range r.Tools {
		if tl.Name == tool {
			return tl.Description
		}
	}
	return ""
}

// result is the tool result a request carries for call, and whether it is
// an error.
func (r sentRequest) result(call string) (found, isError bool) {
	for _, m := range r.Messages {
		var blocks []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
			IsError   bool   `json:"is_error"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && b.ToolUseID == call {
				return true, b.IsError
			}
		}
	}
	return false, false
}

// seedPull gives the fake GitHub the pull request 815 that a mention asks
// about.
func seedPull(t *testing.T, f *fakes) {
	t.Helper()
	pr := github.Context{}
	pr.Subject.Number, pr.Subject.Title, pr.Subject.State = 815, "Show agents and failures inside background tasks", "open"
	pr.Subject.Body = "The console lists each background task with the agents it called."
	pr.Subject.Head.SHA, pr.Subject.Head.Ref = strings.Repeat("ab", 20), "feat/background-agents"
	pr.Subject.User.Login, pr.Subject.User.ID = "octocat", 583231
	if err := f.githubFor("token-gh").SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 815}, pr); err != nil {
		t.Fatal(err)
	}
}

// The entry agent's tool definitions alone took nearly all the text fields
// the guard reads in a project it inspects with its model, so its second
// request was refused and the run failed. A guarded run sends its pinned
// tools and tool_search instead: every request stays within the guard's
// fields, and a tool the search finds is sent from the next step and runs.
func TestTheEntryAgentsGuardedRequestsStayWithinTheGuardsFields(t *testing.T) {
	f := &fakes{}
	p, m := guardedStage(t, f)
	m.CountFields()
	create(t, p, tenant, homedClient(nil))
	seedPull(t, f)
	m.Script(
		guardtest.ToolUse("toolu_1", platform.ToolGetContext, `{"request":"the pull request description"}`),
		guardtest.ToolUse("toolu_2", "tool_search", `{"query":"list the workspace's open alerts"}`),
		guardtest.ToolUse("toolu_3", "list_alerts", `{}`),
	)
	run := await(t, p, runtime.RunID(tenant, githubMention(t, p, "mention-fields", 815, "octocat", "@humagen is anything alerting?")), runs.Completed)
	_, decisions, _ := m.Snapshot()
	if m.Refused() != 0 || len(decisions) != 4 {
		t.Fatalf("the guard refused %d requests and approved %d; want the four steps approved (run %s)", m.Refused(), len(decisions), run.Status)
	}
	for i, d := range decisions {
		n := guardtest.TextFields(d.Destination, d.Document)
		t.Logf("request %d: %d text fields", i+1, n)
		if n > dataguard.MaxFields {
			t.Fatalf("request %d has %d text fields, over the guard's %d", i+1, n, dataguard.MaxFields)
		}
	}
	first, found := readRequest(t, decisions[0].Document), readRequest(t, decisions[2].Document)
	for _, want := range []string{platform.ToolGetContext, platform.ToolWebSearch, platform.ToolAgent, "tool_search"} {
		if !slices.Contains(first.toolNames(), want) {
			t.Errorf("the first request offered %v, without %s", first.toolNames(), want)
		}
	}
	// The model is told the held-back tools exist, and to search for one
	// by name before it decides it is unavailable.
	desc := first.description("tool_search")
	for _, want := range []string{"search for it by name before you decide it is unavailable", "Tools you can load:", "create_schedule", "list_alerts"} {
		if !strings.Contains(desc, want) {
			t.Errorf("tool_search tells the model %q, without %q", desc, want)
		}
	}
	if slices.Contains(first.toolNames(), "list_alerts") || !slices.Contains(found.toolNames(), "list_alerts") {
		t.Errorf("the requests offered %v, then %v after the search; want list_alerts found by it", first.toolNames(), found.toolNames())
	}
	if ok, failed := readRequest(t, decisions[3].Document).result("toolu_3"); !ok || failed {
		t.Errorf("list_alerts answered: %v, as an error: %v; want it run", ok, failed)
	}
}

// A deployment without a data guard sends the entry agent every tool it
// has, and no tool_search, as before.
func TestAnUnguardedEntryAgentSendsEveryTool(t *testing.T) {
	f := &fakes{}
	p, m := modelStage(t, f, false)
	r, err := p.Invoke(t.Context(), tag("unguarded-entry", platform.BuiltinEntry))
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, r.ID, runs.Completed)
	sent := m.Sent()
	if len(sent) == 0 {
		t.Fatal("the model was sent nothing")
	}
	got := readRequest(t, sent[0]).toolNames()
	if slices.Contains(got, "tool_search") || !slices.Contains(got, "list_alerts") || !slices.Contains(got, "write_eval_suite") {
		t.Errorf("the request offered %v, want every tool and no tool_search", got)
	}
	if _, decisions, _ := m.Snapshot(); len(decisions) != 0 {
		t.Errorf("an unguarded deployment asked the guard %d times", len(decisions))
	}
}
