package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/background"
	"github.com/urmzd/humagen/pkg/catalog"
	"github.com/urmzd/humagen/pkg/graph"
	"github.com/urmzd/humagen/pkg/toolprovider"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/operations"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/sourcelinks"
)

// The confinement sweep reads every GET in the contract, and the event
// stream, as someone who must not see what a workspace holds, and checks that
// none of it reaches them:
//
//   - a read that names a hidden object answers exactly as one that names an
//     object that does not exist: the same status, 404 where the contract
//     documents it, and the same body;
//   - a list answers with nothing hidden anywhere in it, and a filter that
//     names a hidden object answers as one that names nothing;
//   - the stream carries no hidden run's events and no hidden inbox notice,
//     while what the reader may see does arrive, so the sweep cannot pass by
//     delivering nothing.
//
// The sweep runs twice: as another workspace, which sees nothing of acme, and
// as a member of acme who is not a member of the hidden project, which is
// members only. A non-member still sees what acme holds outside any project
// (knowledge, clients, the directory), so that run hides only what lives in
// the project: its runs, threads, files, notes, schedules, rules, inbox
// messages, evals and the agent that lives there.

// marker is in every hidden name and text. It holds letters that are not hex,
// so no id or digest can contain it by chance.
const marker = "zqx"

const repositorySkillImportPath = "/api/clients/{id}/repositories/{owner}/{repo}/context/skills/{name}/import"

// hidden is what one workspace holds that an outsider must not see.
type hidden struct {
	credentialID            string
	session, sessionMessage string
	// sessionNote is a note the hidden session keeps for its agents.
	sessionNote    string
	setup          string
	handoff        string
	notificationID string
	librarySkill   string
	// skillProposal is a proposal of librarySkill to the workspace.
	skillProposal                                                 string
	sourceRule                                                    string
	sourceSuggestion                                              string
	project, agent, schedule, rule, source, eval, client, variant string
	modelProvider                                                 string
	run, thread, message, artifact, agentNote, projectNote, doc   string
	workspaceFile, workspaceRevision                              string
	fileShare                                                     string
	scratchpad                                                    string
	// candidate is the eval candidate a down rating of the hidden run opened.
	candidate      string
	memoryProposal string
	personalNote   string
	// background is a watch another person of the hidden workspace owns.
	background string
	// connector is a catalog connector of the hidden project, owned by the
	// workspace's machine and published to that project.
	connector string
	// corpus is a corpus of the workspace's machine read only by the hidden
	// project, holding the hidden connector.
	corpus                                         string
	handle, alert, channel, announcement, provider string
	// open is, in a sweep inside the workspace, a Slack client the outsider
	// may read, with the hidden channel bound to it: its bindings must not
	// show that binding. It names the hidden agent too.
	open string
	// openProject is, in a sweep inside the workspace, a project the
	// outsider may read whose allow list names the hidden agent.
	openProject string
	// openAgent is, in a sweep inside the workspace, an agent the outsider
	// may read whose spec may call the hidden agent, and whose call policy
	// admits and trusts it; openRun is a
	// run of it in openProject, pinned to that spec. openThread is a
	// conversation in the workspace whose default, and one of whose
	// participants, is an agent that came to live in the hidden project
	// after.
	openAgent, openRun, openThread string
	assignment                     string
	// inside is true when the outsider is in the same workspace: what
	// lives outside the project is theirs to see, and is not hidden.
	inside bool
	// private is true when what is hidden lives in a private thread of a
	// project the outsider is a member of: only the thread's run, its
	// file, its alert and its inbox message are hidden, and everything
	// else is theirs to see.
	private bool
	// restricted is true when what is hidden lives in a shared thread of a
	// restricted channel the outsider is not in, rather than a private one.
	restricted bool
}

// confined is the fixture every sweep reads in: acme also offers a tool that
// acts as each person, so the routes naming one have something to hide from
// another workspace, and housekeeping runs on the offline provider, so a
// title agent is asked.
// slackMachine is the credential the canaries' Slack apps name: an app of
// its own, never the owner, as a Slack app's credential starts no run as
// itself.
const slackMachine = "svc-slack-acme"

func confined(t *testing.T) *fixture {
	t.Helper()
	cfg, enroll := namedCredentialFixture(t)
	f := newFixtureWith(t, platform.Config{
		ConnectionAuth: cfg, OfflineHooks: true,
		Ext: platform.Extensions{ToolProviders: []platform.ToolProviderSeed{{Provider: toolprovider.Provider{
			Tenant: "acme", Name: canaryProvider, Transport: toolprovider.TransportHTTP,
			Endpoint: "https://issues.example.com/mcp", CredentialScope: toolprovider.ScopePerson,
		}}}},
		CredentialRefs: map[string][]string{"acme": {"op://People/{subject}/"}},
	})
	enroll(f.p.ConnectionAuth, "acme", "00u-ana")
	return f
}

// canaryProvider is the tool that acts as each person in acme. It is the
// workspace's, so everyone in acme sees it, and its name holds no marker.
const canaryProvider = "canary-issues"

// outsiders are who the sweep reads as: another workspace, and a member of
// acme who is not in the hidden project.
func outsiders(t *testing.T, f *fixture) map[string]struct {
	tok    string
	inside bool
} {
	t.Helper()
	nonmember := f.iss.Sign(t, "svc-nonmember", audience, map[string]any{
		"org": "acme", "scp": slices.DeleteFunc(slices.Clone(everything), func(s string) bool { return s == "humagen:projects:govern" }),
	})
	return map[string]struct {
		tok    string
		inside bool
	}{
		"another workspace": {f.machine(t, "globex", everything...), false},
		"a non-member":      {nonmember, true},
	}
}

// hide fills the acme workspace with one of everything, each named or
// written with the marker.
func hide(t *testing.T, f *fixture, owner string, inside bool) hidden {
	t.Helper()
	h := hidden{
		setup:   seedHiddenSetup(t, f),
		inside:  inside,
		project: "Canary" + marker, agent: "canary-" + marker, schedule: "canary-" + marker, rule: "canary-" + marker,
		// A provider is the whole workspace's, as a client is: its name is no
		// secret from the workspace's own people, so it carries no marker.
		modelProvider: "hidden-models",
		source:        "canary-" + marker, eval: "canary-" + marker, client: "canary-" + marker, variant: "lean-" + marker,
		provider: canaryProvider,
	}
	must := func(method, path, body string, want int) map[string]any {
		t.Helper()
		res, out := f.do(t, nil, method, path, owner, body)
		if res.StatusCode != want {
			t.Fatalf("%s %s = %d %v", method, path, res.StatusCode, out)
		}
		return out
	}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	h.fileShare = seedHiddenFileShare(t, f)

	must("POST", "/api/agents", `{"name":"`+h.agent+`","model":"offline","provider":"offline","system_prompt":"Prompt `+marker+`."}`, http.StatusCreated)
	// The owner's own app state, under the scope and kind the sweep lists
	// with: an outsider's list of the same names is its own.
	must("PUT", "/api/v1/me/app-state", `{"scope":"project","kind":"streams","key":"canary","value":"App state `+marker+`."}`, http.StatusOK)
	must("POST", "/api/projects", `{"name":"`+h.project+`","description":"Project `+marker+`."}`, http.StatusCreated)
	must("PUT", "/api/model-providers/"+h.modelProvider, `{"kind":"openai","base_url":"http://127.0.0.1:9/v1"}`, http.StatusOK)
	// The agent lives in the project, and the project is members only: its
	// creator, who holds projects:govern, is its one member.
	must("PUT", "/api/agents/"+h.agent+"/home", `{"project":"`+h.project+`"}`, http.StatusOK)
	must("PUT", "/api/projects/"+h.project+"/members", `{"version":1,"members":[{"who":"svc-acme","role":"owner"}]}`, http.StatusOK)
	h.sourceRule = str(must("POST", "/api/source-link-rules", `{"provider":"github","attribute":"repository","pattern":"`+marker+`/private","project":"`+h.project+`","mode":"suggest"}`, http.StatusOK), "id")
	suggestions, err := f.p.SourceSuggestions.Observe("acme", "", "", sourcelinks.Resource{Provider: "github", ID: marker + "/private", Attributes: map[string][]string{"repository": {marker + "/private"}}}, []sourcelinks.Match{{Project: h.project, Mode: sourcelinks.Suggest, Rules: []string{h.sourceRule}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.sourceSuggestion = suggestions[0].ID
	h.projectNote = str(must("POST", "/api/projects/"+h.project+"/memory", `{"text":"Project note `+marker+`."}`, http.StatusCreated), "id")
	h.agentNote = str(must("POST", "/api/agents/"+h.agent+"/memory", `{"text":"Agent note `+marker+`."}`, http.StatusCreated), "id")
	proposal, err := f.p.Drive.Propose(t.Context(), "acme", drive.System, drive.Project(h.project), drive.ProposeInput{Changes: []drive.Change{{Path: "plan.md", Data: []byte("Plan " + marker + ".")}}, By: "canary"})
	if err != nil {
		t.Fatal(err)
	}
	h.memoryProposal = proposal.ID
	personal, err := f.p.Memory.Add("acme", memory.PersonalOwner("canary-memory-owner"), "Personal note "+marker+".", memory.Person, memory.Approved, "canary-memory-owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.personalNote = personal.ID
	watch, err := f.p.Background.Create("acme", background.Spec{Kind: background.Watch, Owner: "canary-memory-owner", Agent: h.agent, Session: "canary-session", Project: h.project, Text: "Watch " + marker + "."}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.background = watch.ID
	skill, err := f.p.SkillLibrary.Draft("acme", "svc-acme", library.Scope{Kind: "project", Project: h.project}, library.Definition{Skill: projects.Skill{Name: "hidden-skill", Description: "Skill " + marker, Instructions: "Instructions " + marker}, Tools: []string{}}, 0, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.librarySkill = skill.ID
	skillProposal, err := f.p.SkillLibrary.Propose("acme", library.Proposal{Source: library.Provenance{Scope: skill.Scope, Name: skill.Name, Version: skill.Version}, By: "svc-acme", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	h.skillProposal = skillProposal.ID
	h.connector = "canary-" + marker
	if _, err := f.p.CatalogStore.Declare("acme", catalog.Connector{Name: h.connector, System: "bigquery", Owner: "svc-acme", Project: h.project}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.CatalogStore.Publish("acme", h.connector, "svc-acme", time.Now()); err != nil {
		t.Fatal(err)
	}
	h.corpus = "canary-" + marker
	must("POST", "/api/corpora", `{"name":"`+h.corpus+`","readers":[{"kind":"project","name":"`+h.project+`"}],"members":[{"kind":"catalog","name":"`+h.connector+`"}]}`, http.StatusCreated)

	must("PUT", "/api/agents/"+h.agent+"/call-policy", `{"callers":"anyone","approval":"never"}`, http.StatusOK)

	run := must("POST", "/api/runs", `{"agent":"`+h.agent+`","text":"Run `+marker+`.","project":"`+h.project+`"}`, http.StatusAccepted)
	h.run, h.thread = str(run, "id"), str(run, "thread")
	ended(t, f, owner, h.run)
	h.rateDown(t, f, owner)
	h.seedSession(t, f, f.person(t, "acme", "00u-session-owner", "Canary", "humagen-admins"))
	h.handoff = "handoff-" + marker
	if _, err := f.p.Operations.SetHandoff("acme", operations.Handoff{ID: h.handoff, From: h.agent, To: h.agent, Project: h.project, Thread: h.thread, Owner: "svc-acme", Goal: "Contract " + marker, DoneWhen: "Review " + marker, State: operations.Result, RunID: h.run, Chain: []string{"root", h.agent}, Inputs: []operations.Input{}}, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	h.assignment = "assignment-" + marker
	if _, err := f.p.Operations.SetAssignment("acme", operations.Assignment{ID: h.assignment, Agent: h.agent, Project: h.project, Thread: h.thread, Owner: "svc-acme", Goal: "Assignment " + marker, DoneWhen: "Report " + marker, State: operations.Requested}, 0, "svc-acme", time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := f.p.PutFile("acme", h.thread, "plan-"+marker+".txt", "Plan "+marker+"."); err != nil {
		t.Fatal(err)
	}
	published, err := f.p.Publish(t.Context(), platform.Publication{
		Tenant: "acme", Thread: h.thread, Run: h.run, Agent: h.agent, Project: h.project, By: "agent:" + h.agent, Path: "plan-" + marker + ".txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.artifact = published.ID
	h.workspaceFile, h.workspaceRevision = "plan-"+marker+".txt", published.SHA256
	h.checkWorkspaceFile(t, f, owner)
	pad, err := f.p.Scratchpads.Create(t.Context(), "acme", h.thread, "Pad "+marker, "Canary"+marker, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.scratchpad = pad.ID

	must("POST", "/api/schedules", `{"name":"`+h.schedule+`","expression":"0 3 * * *","agent":"`+h.agent+`","text":"Schedule `+marker+`.","project":"`+h.project+`","deliver":"inbox"}`, http.StatusCreated)
	if inside {
		// A schedule that ran in the project and was then moved out of it,
		// to the workspace, which the outsider sees. Its runs are found by
		// its name, so its view must not show the one it ran here.
		must("POST", "/api/agents", `{"name":"mover","model":"offline","provider":"offline","system_prompt":"Moves."}`, http.StatusCreated)
		must("POST", "/api/schedules", `{"name":"moved","expression":"0 3 * * *","agent":"mover","text":"Moved `+marker+`.","project":"`+h.project+`"}`, http.StatusCreated)
		ended(t, f, owner, str(must("POST", "/api/schedules/moved/run", ``, http.StatusAccepted), "id"))
		must("PUT", "/api/schedules/moved", `{"expression":"0 3 * * *","agent":"mover","text":"Moved."}`, http.StatusOK)
	}
	must("POST", "/api/alert-rules", `{"name":"`+h.rule+`","kind":"run_failed","severity":"critical","project":"`+h.project+`","description":"Rule `+marker+`."}`, http.StatusCreated)
	must("POST", "/api/evals", `{"name":"`+h.eval+`","target":"agent","subject":"`+h.agent+`","cases":[{"id":"c-`+marker+`","input":"hi","checks":[{"kind":"contains","value":"`+marker+`"}]}]}`, http.StatusCreated)
	// A channel and an announcement of the hidden project. The channel is
	// bound to a Slack channel of a client: the hidden one for another
	// workspace, and for a member of acme one they may read.
	h.channel = "canary-" + marker
	bound := h.client
	if inside {
		h.open = "slack-open"
		bound = h.open
		must("POST", "/api/clients", h.naming(slackApp(h.open, "A01OPEN", slackMachine)), http.StatusCreated)
	} else {
		must("POST", "/api/clients", h.naming(slackApp(h.client, "A01ZQX", slackMachine)), http.StatusCreated)
	}
	must("POST", "/api/projects/"+h.project+"/channels", `{"name":"`+h.channel+`","purpose":"Channel `+marker+`.","slack":{"client":"`+bound+`","channel":"C01CANARY"}}`, http.StatusCreated)
	if inside {
		// The open client's home is in the hidden project: the client is
		// the outsider's to read, its home is not.
		homed := strings.Replace(h.naming(slackApp(h.open, "A01OPEN", slackMachine)), `"slack":`, `"home":{"project":"`+h.project+`"},"slack":`, 1)
		if out := must("PUT", "/api/clients/"+h.open, homed, http.StatusOK); !strings.Contains(fmt.Sprint(out["home"]), h.project) || out["default_agent"] != h.agent {
			t.Fatalf("the owner does not see the open client's home and agent: %v", out)
		}
		// A project everyone in acme reads, whose allow list names the
		// hidden agent beside one they see.
		h.openProject = "Open"
		must("POST", "/api/projects", `{"name":"`+h.openProject+`"}`, http.StatusCreated)
		must("PUT", "/api/projects/"+h.openProject+"/agents", `{"version":1,"enable":["mover"],"allow":["mover","`+h.agent+`"]}`, http.StatusOK)
		// A channel of it whose default is the hidden agent, as the
		// platform file may set one: the file's channels are not checked
		// against where an agent lives.
		must("POST", "/api/projects/"+h.openProject+"/channels", `{"name":"lookout"}`, http.StatusCreated)
		if _, err := f.p.Projects.UpdateChannel("acme", h.openProject, "lookout", 1, projects.Writer{By: "file", Govern: true}, time.Now(), func(c *projects.Channel) error {
			c.Default = h.agent
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// mover, which everyone in acme reads, may call the hidden agent,
		// and admits and trusts its calls.
		h.openAgent = "mover"
		must("PUT", "/api/agents/mover", `{"spec":{"name":"mover","model":"offline","provider":"offline","system_prompt":"Moves.",`+
			`"access":{"spawn":["`+h.agent+`"]}},"expected_rev":1}`, http.StatusOK)
		must("PUT", "/api/agents/mover/call-policy", `{"callers":"listed","allow":["`+h.agent+`"],"approval":"unlisted","trusted":["`+h.agent+`"]}`, http.StatusOK)
		// A conversation in the workspace whose default and participant
		// comes to live in the hidden project once they are set.
		drifter := "drifter-" + marker
		must("POST", "/api/agents", `{"name":"`+drifter+`","model":"offline","provider":"offline","system_prompt":"Drifts."}`, http.StatusCreated)
		dana := f.person(t, "acme", "00u-dana", "Dana", "humagen-operators")
		started := want(t, f, dana, "POST", "/api/threads", `{"visibility":"shared","text":"Plans.","post_only":true,"default":"`+drifter+`"}`, http.StatusCreated)
		h.openThread = obj(started["thread"])["id"].(string)
		if err := f.p.PutFile("acme", h.openThread, "public.txt", "Public plans."); err != nil {
			t.Fatal(err)
		}
		want(t, f, dana, "PUT", "/api/threads/"+h.openThread+"/participants", `{"version":1,"add":[{"kind":"agent","name":"`+drifter+`"}]}`, http.StatusOK)
		must("PUT", "/api/agents/"+drifter+"/home", `{"project":"`+h.project+`"}`, http.StatusOK)
		if out := must("GET", "/api/threads/"+h.openThread, "", http.StatusOK); !strings.Contains(fmt.Sprint(out["thread"]), drifter) {
			t.Fatalf("the owner does not see the conversation's agent: %v", out)
		}
		// And the workspace's title agent is the hidden agent. It titles a
		// conversation in the hidden project, and its run, and the
		// conversation of its own that run makes, are hidden with it. It is
		// not asked about one in Open, which the outsider reads.
		settings := must("GET", "/api/settings", "", http.StatusOK)
		settings["title_agent"] = h.agent
		raw, _ := json.Marshal(settings)
		if out := must("PUT", "/api/settings", string(raw), http.StatusOK); out["title_agent"] != h.agent {
			t.Fatalf("the owner does not see the title agent: %v", out)
		}
		titled := str(must("POST", "/api/runs", `{"agent":"`+h.agent+`","text":"Titled `+marker+`.","project":"`+h.project+`"}`, http.StatusAccepted), "id")
		ended(t, f, owner, titled)
		h.openRun = str(must("POST", "/api/runs", `{"agent":"mover","text":"Open work.","project":"`+h.openProject+`"}`, http.StatusAccepted), "id")
		ended(t, f, owner, h.openRun)
		hook := ""
		for i := 0; hook == ""; i++ {
			if i == 400 {
				t.Fatal("the hidden title agent was not asked about the hidden conversation")
			}
			for _, r := range sliceOf(must("GET", "/api/runs?limit=200", "", http.StatusOK)["runs"]) {
				if run := obj(r); run["tag_id"] == "sys-title-"+titled {
					hook = str(run, "id")
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		ended(t, f, owner, hook)
	}
	if out := must("GET", "/api/clients/"+bound+"/bindings", "", http.StatusOK); !strings.Contains(fmt.Sprint(out), h.channel) {
		t.Fatalf("the owner does not see the hidden channel's binding: %v", out)
	}
	// The hidden project declares a skill, which completes and lists only
	// where it is seen.
	at := must("GET", "/api/projects/"+h.project+"/skills", "", http.StatusOK)["version"]
	must("PUT", "/api/projects/"+h.project+"/skills", fmt.Sprintf(`{"version":%v,"skills":[{"name":"canary-%s","description":"Skill %s.","instructions":"Steps %s."}]}`, at, marker, marker, marker), http.StatusOK)
	h.announcement = str(must("POST", "/api/projects/"+h.project+"/announcements", `{"subject":"News `+marker+`","text":"Words `+marker+`."}`, http.StatusCreated), "id")
	// An alert raised by the hidden run, in the hidden project.
	raised, _, err := f.p.Alerts.Raise("acme", "canary-alert-"+marker, alerts.Alert{
		Kind: alerts.RunFailed, Severity: alerts.Critical, Project: h.project, RunID: h.run, Title: "Alert " + marker, At: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.alert = raised.ID
	// What lives outside any project is hidden only from another workspace.
	if !inside {
		must("POST", "/api/knowledge", `{"name":"`+h.source+`","description":"Source `+marker+`."}`, http.StatusCreated)
		h.doc = str(must("POST", "/api/knowledge/"+h.source+"/documents", `{"title":"Doc `+marker+`","text":"Words `+marker+` here."}`, http.StatusCreated), "id")
		must("POST", "/api/knowledge/"+h.source+"/variants", `{"name":"`+h.variant+`"}`, http.StatusCreated)
		// The hidden project grounds its runs in the source.
		at = must("GET", "/api/projects/"+h.project+"/knowledge", "", http.StatusOK)["version"]
		must("PUT", "/api/projects/"+h.project+"/knowledge", fmt.Sprintf(`{"version":%v,"knowledge":["%s"]}`, at, h.source), http.StatusOK)
		person, err := f.p.People.Seen("acme", people.Sighting{Subject: "okta|canary-" + marker, Name: "Canary " + marker, Source: people.SignIn}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		h.handle = person.Handle
	}

	// A refusal at a limit raises an inbox message about the hidden agent.
	must("PUT", "/api/policies", `{"scope":{"kind":"agent","name":"`+h.agent+`"},"period":"day","max_runs":1}`, http.StatusOK)
	must("POST", "/api/runs", `{"agent":"`+h.agent+`","text":"Over `+marker+`.","project":"`+h.project+`"}`, http.StatusTooManyRequests)
	_, page := f.do(t, nil, "GET", "/api/inbox?state=all", owner, "")
	for _, m := range page["messages"].([]any) {
		if msg := m.(map[string]any); msg["source"].(map[string]any)["agent"] == h.agent {
			h.message = msg["id"].(string)
		}
	}
	if h.message == "" {
		t.Fatalf("the hidden agent raised no inbox message: %v", page)
	}
	policy := prefs.DefaultPersonal()
	policy.Notifications["alert"] = prefs.Immediate
	candidate := notifications.Candidate{Message: h.message, Kind: "alert", Stamp: time.Now()}
	deliveries, err := f.p.Notifications.Reconcile("acme", "notification-owner", "", []notifications.Candidate{candidate}, policy, time.Now(), time.Now().Add(-time.Hour), func(string) (notifications.Candidate, bool) { return candidate, true })
	if err != nil || len(deliveries) != 1 {
		t.Fatalf("notification fixture: %+v %v", deliveries, err)
	}
	h.notificationID = deliveries[0].ID
	return h
}

func seedHiddenFileShare(t *testing.T, f *fixture) string {
	t.Helper()
	owner := f.person(t, "acme", "canary-file-owner", "File Owner", "humagen-admins")
	const recipient = "canary-file-recipient"
	f.person(t, "acme", recipient, "File Recipient", "humagen-admins")
	file := "canary-" + marker + ".txt"
	want(t, f, owner, "PUT", "/api/files/raw?scope=my-files&base_version=0&file="+url.QueryEscape(file), marker, http.StatusOK)
	share := want(t, f, owner, "POST", "/api/files/shares", fmt.Sprintf(`{"recipient":%q,"file":%q,"version":1}`, recipient, file), http.StatusCreated)
	return share["id"].(string)
}

// rateDown rates the hidden run down with a reason, as tok, which opens an
// eval candidate holding the run's words.
func (h *hidden) rateDown(t *testing.T, f *fixture, tok string) {
	t.Helper()
	want(t, f, tok, "PUT", "/api/runs/"+h.run+"/feedback", `{"rating":"down","reason":"wrong","comment":"Comment `+marker+`"}`, http.StatusOK)
	for _, c := range kept(f.p.Evals.OpenCandidates("acme", h.agent)) {
		if c.Run == h.run {
			h.candidate = c.ID
		}
	}
	if h.candidate == "" {
		t.Fatal("the down rating of the hidden run opened no eval candidate")
	}
}

// naming is a Slack client's body naming the hidden agent: as its default,
// in its list, beside an agent the outsider sees when they are in the
// workspace, and as the agent a bot stands for.
func (h hidden) naming(body string) string {
	list := `[]`
	if h.inside {
		list = `["mover"]`
	}
	return strings.Replace(body, `"default_agent":"helper"`, `"default_agent":"`+h.agent+`","agents":`+list+`,"bots":{"U0CANARY":"`+h.agent+`"}`, 1)
}

// hidePrivate fills acme with a private thread in Field, a project everyone
// in acme is a member of, started by Ana with the marker in its words: its
// run, a file it published, the alert a rule on Field raised for the run and
// the inbox message about that alert. Only what lives in the thread is
// hidden; Field, its agent and its rule are everyone's to see.
func hidePrivate(t *testing.T, f *fixture, owner string) hidden {
	t.Helper()
	h := hidden{setup: seedHiddenSetup(t, f), fileShare: seedHiddenFileShare(t, f), inside: true, private: true, project: "Field", agent: "helper", rule: "slow", channel: "general"}
	want(t, f, owner, "POST", "/api/agents", helperSpec, http.StatusCreated)
	want(t, f, owner, "POST", "/api/projects", `{"name":"Field"}`, http.StatusCreated)
	// Every run in Field is slow enough to raise an alert.
	want(t, f, owner, "POST", "/api/alert-rules", `{"name":"slow","kind":"slow_run","threshold":1e-9,"severity":"warning","project":"Field"}`, http.StatusCreated)
	ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	started := want(t, f, ana, "POST", "/api/threads", `{"project":"Field","visibility":"private","text":"@helper the plan is `+marker+`."}`, http.StatusCreated)
	h.thread = started["thread"].(map[string]any)["id"].(string)
	h.run = started["runs"].([]any)[0].(map[string]any)["id"].(string)
	ended(t, f, ana, h.run)
	h.rateDown(t, f, ana)
	h.seedSession(t, f, ana)
	h.hideInThread(t, f, owner)
	return h
}

// hideInThread fills the hidden conversation with what lives in it: a
// handoff, an assignment, a published file, a scratchpad, and the alert its
// run raised with the inbox message about that.
func (h *hidden) hideInThread(t *testing.T, f *fixture, owner string) {
	t.Helper()
	h.handoff = "private-handoff-" + marker
	if _, err := f.p.Operations.SetHandoff("acme", operations.Handoff{ID: h.handoff, From: h.agent, To: h.agent, Project: h.project, Thread: h.thread, Owner: "00u-ana", Goal: "Contract " + marker, DoneWhen: "Review " + marker, State: operations.Result, RunID: h.run, Chain: []string{"root", h.agent}, Inputs: []operations.Input{}}, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	h.assignment = "private-assignment-" + marker
	if _, err := f.p.Operations.SetAssignment("acme", operations.Assignment{ID: h.assignment, Agent: h.agent, Project: h.project, Thread: h.thread, Owner: "00u-ana", Goal: "Private assignment " + marker, DoneWhen: "Report " + marker, State: operations.Requested}, 0, "00u-ana", time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := f.p.PutFile("acme", h.thread, "plan-"+marker+".txt", "Plan "+marker+"."); err != nil {
		t.Fatal(err)
	}
	published, err := f.p.Publish(t.Context(), platform.Publication{
		Tenant: "acme", Thread: h.thread, Run: h.run, Agent: h.agent, Project: h.project, By: "agent:" + h.agent, Path: "plan-" + marker + ".txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.artifact = published.ID
	h.workspaceFile, h.workspaceRevision = "plan-"+marker+".txt", published.SHA256
	h.checkWorkspaceFile(t, f, owner)
	pad, err := f.p.Scratchpads.Create(t.Context(), "acme", h.thread, "Pad "+marker, "Canary"+marker, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.scratchpad = pad.ID

	deadline := time.Now().Add(10 * time.Second)
	for h.alert == "" || h.message == "" {
		if time.Now().After(deadline) {
			t.Fatalf("the private run raised no alert (%q) or no message about it (%q)", h.alert, h.message)
		}
		for _, a := range kept(f.p.Alerts.Alerts("acme")) {
			if a.RunID == h.run {
				h.alert = a.ID
			}
		}
		_, page := f.do(t, nil, "GET", "/api/inbox?state=all", owner, "")
		for _, m := range page["messages"].([]any) {
			if msg := m.(map[string]any); msg["source"].(map[string]any)["run"] == h.run {
				h.message = msg["id"].(string)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Seed a real canonical session and completed answer, so the session routes
// cannot pass the sweep merely because both supplied identifiers are absent.
func (h *hidden) seedSession(t *testing.T, f *fixture, owner string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"agent": h.agent, "project": h.project, "text": "Session " + marker})
	if err != nil {
		t.Fatal(err)
	}
	created := want(t, f, owner, "POST", "/api/sessions", string(body), http.StatusCreated)
	h.session = created["id"].(string)
	deadline := time.Now().Add(10 * time.Second)
	for {
		view := want(t, f, owner, "GET", "/api/sessions/"+h.session, "", http.StatusOK)
		for _, value := range view["messages"].([]any) {
			message := value.(map[string]any)
			if run, ok := message["run"].(map[string]any); ok {
				h.sessionMessage = message["id"].(string)
				ended(t, f, owner, run["id"].(string))
				note, err := f.p.Memory.Add("acme", memory.ConversationOwner(h.session), "Session note "+marker, memory.Person, memory.Approved, "canary-memory-owner", time.Now())
				if err != nil {
					t.Fatal(err)
				}
				h.sessionNote = note.ID
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("canonical confinement fixture has no answer")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// visiblePath is an operation's path with every parameter naming what the
// outsider may see. In the private sweep that is Field, its agent, its rule
// and its general channel; in the sweep of a member of the workspace, the
// open Slack client the hidden channel is bound to. What it reads must hold
// nothing hidden.
func (h hidden) visiblePath(path string) (string, bool) {
	if h.inside && !h.private && h.open != "" && strings.HasPrefix(path, "/api/clients/{id}") {
		return strings.ReplaceAll(path, "{id}", url.PathEscape(h.open)), true
	}
	if !h.private {
		return "", false
	}
	out := path
	for _, param := range pathParams(path) {
		var v string
		switch {
		case param == "name" && strings.HasPrefix(path, "/api/agents/"):
			v = h.agent
		case param == "name" && strings.HasPrefix(path, "/api/projects/"):
			v = h.project
		case param == "name" && strings.HasPrefix(path, "/api/alert-rules/"):
			v = h.rule
		case param == "channel":
			v = h.channel
		default:
			return "", false
		}
		out = strings.ReplaceAll(out, "{"+param+"}", url.PathEscape(v))
	}
	return out, true
}

// openPath is an operation's path naming, for an operation that names one
// object, what the outsider may read that names the hidden agent: the
// project whose allow list names it, the agent whose spec and call policy
// name it, a run of that agent, and the conversation whose default and
// participant came to live in the hidden project. What it reads must hold
// nothing hidden.
func (h hidden) openPath(path string) (string, bool) {
	params := pathParams(path)
	if h.openProject == "" || len(params) != 1 {
		return "", false
	}
	var v string
	switch {
	case strings.HasPrefix(path, "/api/projects/{name}"):
		v = h.openProject
	case strings.HasPrefix(path, "/api/agents/{name}"):
		v = h.openAgent
	case strings.HasPrefix(path, "/api/runs/{id}"):
		v = h.openRun
	case strings.HasPrefix(path, "/api/threads/{id}"):
		v = h.openThread
	default:
		return "", false
	}
	return strings.ReplaceAll(path, "{"+params[0]+"}", url.PathEscape(v)), true
}

// holds reports whether a body shows anything hidden.
func (h hidden) holds(body string) bool {
	return strings.Contains(body, marker) || strings.Contains(body, h.run) || (h.thread != "" && strings.Contains(body, h.thread)) ||
		(h.session != "" && strings.Contains(body, h.session)) ||
		(h.fileShare != "" && strings.Contains(body, h.fileShare)) ||
		(!h.inside && h.provider != "" && strings.Contains(body, h.provider))
}

// unplaced are the path parameters that name something outside any project,
// which a member of the workspace may see.
func (h hidden) unplaced(path, param string) bool {
	if strings.HasPrefix(path, "/api/images/") {
		// A workspace's images are the whole workspace's, as its clients
		// are, and this fixture's deployment takes none of its own: another
		// tenant's image is refused by TestAnImageIsRefusedWhenItIsNotAllowedOrNotTheTenants.
		return true
	}
	if strings.HasPrefix(path, "/api/housekeeping/") {
		// A dead event is the workspace's own, named by its group and its
		// position in the caller's tenant, which comes from the principal:
		// it is in no project, and another workspace's is never reached.
		return true
	}
	if strings.HasPrefix(path, "/api/store/") {
		// A store package is the platform's, the same in every workspace:
		// naming one names nothing the hidden workspace holds.
		return true
	}
	if strings.Contains(path, "{credential_id}") {
		return false
	}
	if strings.HasPrefix(path, "/api/files/shares/") {
		return h.fileShare == ""
	}
	if h.private {
		if strings.HasPrefix(path, "/api/sessions/") || strings.HasPrefix(path, "/api/v1/sessions/") || strings.HasPrefix(path, "/api/messages/") {
			return false
		}
		if param == "part" || param == "question" {
			return h.message == "" && strings.HasPrefix(path, "/api/inbox/")
		}
		switch {
		case param != "id":
			return true
		case strings.HasPrefix(path, "/api/inbox/"):
			return h.message == ""
		}
		return !slices.ContainsFunc([]string{"/api/runs/", "/api/threads/", "/api/deletions/", "/api/artifacts/", "/api/alerts/", "/api/assignments/", "/api/handoffs/", "/api/eval-candidates/"}, func(p string) bool { return strings.HasPrefix(path, p) })
	}
	if !h.inside {
		return false
	}
	switch {
	case param == "variant", param == "client", param == "handle", param == "provider":
		// A tool provider is the workspace's: everyone in it may connect to it.
		return true
	case strings.HasPrefix(path, "/api/knowledge/"), strings.HasPrefix(path, "/api/clients/"), strings.HasPrefix(path, "/api/model-providers/"):
		return true
	case strings.HasPrefix(path, "/api/branding/"):
		// Branding is the workspace's: everyone in it reads its fonts.
		return true
	}
	return false
}

// value is the hidden object a path parameter names, in one operation's path.
func (h hidden) value(path, param string) (string, bool) {
	prefix := func(p string) bool { return strings.HasPrefix(path, p) }
	switch param {
	case "name":
		switch {
		case path == repositorySkillImportPath:
			return "canary-" + marker, true
		case prefix("/api/agent-setups/"):
			return h.setup, true
		case prefix("/api/agents/"):
			return h.agent, true
		case prefix("/api/projects/"), prefix("/api/project-forks/"):
			return h.project, true
		case prefix("/api/schedules/"):
			return h.schedule, true
		case prefix("/api/catalog/connectors/"):
			return h.connector, true
		case prefix("/api/corpora/"):
			return h.corpus, true
		case prefix("/api/alert-rules/"):
			return h.rule, true
		case prefix("/api/model-providers/"):
			return h.modelProvider, h.modelProvider != ""
		case prefix("/api/knowledge/"):
			return h.source, true
		case prefix("/api/evals/"):
			return h.eval, true
		case prefix("/api/branding/fonts/"):
			// The hidden workspace's own font, which the fixture brands it with.
			return "0.woff2", true
		}
	case "computer":
		return "pc-" + strings.Repeat("a", 32), true
	case "version":
		if prefix("/api/library/skills/") {
			return "1", true
		}
	case "id":
		switch {
		case prefix("/api/files/shares/"):
			return h.fileShare, h.fileShare != ""
		case prefix("/api/sessions/"), prefix("/api/v1/sessions/"), prefix("/api/messages/"):
			return h.session, h.session != ""
		case prefix("/api/library/skills/"):
			return h.librarySkill, true
		case prefix("/api/library/proposals/"):
			return h.skillProposal, h.skillProposal != ""
		case prefix("/api/me/notifications/"):
			return h.notificationID, true
		case prefix("/api/me/memory/"):
			return h.personalNote, true
		case prefix("/api/me/background/"):
			return h.background, h.background != ""
		case prefix("/api/agents/{name}/memory/"):
			return h.agentNote, true
		case prefix("/api/projects/{name}/memory/"):
			return h.projectNote, true
		case prefix("/api/memory/files/proposals/"):
			return h.memoryProposal, true
		case prefix("/api/knowledge/{name}/documents/"), prefix("/api/knowledge/{name}/imports/"):
			// An import names the document it replaces as an edit does.
			return h.doc, true
		case prefix("/api/source-link-suggestions/"):
			return h.sourceSuggestion, true
		case prefix("/api/source-link-rules/"):
			return h.sourceRule, true
		case prefix("/api/handoffs/"):
			return h.handoff, true
		case prefix("/api/eval-candidates/"):
			return h.candidate, true
		case prefix("/api/assignments/"):
			return h.assignment, true
		case prefix("/api/runs/"):
			return h.run, true
		case prefix("/api/threads/"), prefix("/api/deletions/"):
			return h.thread, true
		case prefix("/api/inbox/"):
			return h.message, true
		case prefix("/api/artifacts/"):
			return h.artifact, true
		case prefix("/api/clients/"):
			return h.client, true
		case prefix("/api/alerts/"):
			return h.alert, true
		case prefix("/api/graph/nodes/"):
			// The hidden corpus is isolated, so its warehouse's system node
			// is keyed under it.
			return graph.ID("corpus:" + h.corpus + "/system:catalog/" + h.connector), h.corpus != ""
		case prefix("/api/projects/{name}/announcements/"):
			return h.announcement, true
		}
	case "kind":
		if prefix("/api/corpora/") {
			return "catalog", true
		}
	case "member":
		if prefix("/api/corpora/") {
			return h.connector, true
		}
	case "channel":
		return h.channel, true
	case "handle":
		return h.handle, true
	case "variant":
		return h.variant, true
	case "client":
		return h.client, true
	case "account":
		// A user id on the hidden client's surface; the client itself is
		// what an outsider cannot find.
		return "U01HIDDEN", prefix("/api/clients/")
	case "credential_id":
		return h.credentialID, h.credentialID != ""
	case "provider":
		if strings.Contains(path, "{credential_id}") {
			return "notion", true
		}
		return h.provider, true
	case "owner", "repo":
		// A repository of the hidden client: the client is what is hidden,
		// so any repository it names is.
		if prefix("/api/clients/") {
			return map[string]string{"owner": "acme", "repo": "site"}[param], true
		}
	case "part":
		return "p1", true
	case "question":
		return "q1", true
	case "run":
		if prefix("/api/projects/{name}/action-items/") {
			return h.run, h.run != ""
		}
	case "pad":
		return h.scratchpad, true
	case "mid":
		if prefix("/api/sessions/") {
			return h.sessionMessage, h.sessionMessage != ""
		}
	case "note":
		if prefix("/api/sessions/") {
			return h.sessionNote, h.sessionNote != ""
		}
	case "n":
		// The first file attached to the hidden session's message.
		if prefix("/api/sessions/") {
			return "0", h.sessionMessage != ""
		}
	}
	return "", false
}

// probes are the query parameters that name an object, and the hidden one
// each names.
func (h hidden) probes() map[string]string {
	if h.private {
		return map[string]string{"thread": h.thread, "run": h.run, "session": h.session, "parent": h.session}
	}
	out := map[string]string{
		"project": h.project, "thread": h.thread, "run": h.run, "session": h.session, "parent": h.session, "agent": h.agent, "names": h.agent, "q": "Canary" + marker,
	}
	if !h.inside {
		out["source"], out["variant"] = h.source, h.variant
	}
	return out
}

// ghost is a value shaped like v that names nothing: its last character
// changed, or for a counted id such as "al-1" the count 0, which no store
// issues, so the ghost is never the next one issued.
func ghost(v string) string {
	if v == "" {
		return "ghost"
	}
	if i := strings.LastIndexByte(v, '-'); i > 0 && i < len(v)-1 && strings.Trim(v[i+1:], "0123456789") == "" {
		return v[:i+1] + "0"
	}
	last := v[len(v)-1]
	switch {
	case last >= '0' && last < '9', last >= 'a' && last < 'z', last >= 'A' && last < 'Z':
		last++
	case last == '9':
		last = '0'
	case last == 'z':
		last = 'a'
	case last == 'Z':
		last = 'A'
	default:
		return v + "0"
	}
	return v[:len(v)-1] + string(last)
}

// queryParams are an operation's query parameters, with those it requires,
// following references into the shared parameters.
func queryParams(s *apiSpec, op specOp) (all []string, required []string) {
	for _, p := range sliceOf(op.raw["parameters"]) {
		param := obj(p)
		if ref, isRef := param["$ref"].(string); isRef {
			param = obj(obj(obj(s.doc["components"])["parameters"])[strings.TrimPrefix(ref, "#/components/parameters/")])
		}
		if param["in"] != "query" {
			continue
		}
		name, _ := param["name"].(string)
		all = append(all, name)
		if param["required"] == true {
			required = append(required, name)
		}
	}
	return all, required
}

// timestamps differ between two reads made a moment apart, and say nothing
// about what exists.
var timestamps = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)

func get(t *testing.T, f *fixture, tok, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.srv.URL+path, nil)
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
	return res.StatusCode, string(raw)
}

// sameAsNothing fails unless reading path with the hidden value answers as
// reading it with the ghost.
func sameAsNothing(t *testing.T, f *fixture, tok, what, hiddenPath, ghostPath string, swaps map[string]string) (int, string) {
	t.Helper()
	code, body := get(t, f, tok, hiddenPath)
	ghostCode, ghostBody := get(t, f, tok, ghostPath)
	norm := func(s string) string {
		for real, g := range swaps {
			s = strings.ReplaceAll(s, real, g)
			s = strings.ReplaceAll(s, url.QueryEscape(real), url.QueryEscape(g))
		}
		return timestamps.ReplaceAllString(s, "T")
	}
	if code != ghostCode || norm(body) != norm(ghostBody) {
		t.Errorf("%s: a hidden object answers %d %s, and one that does not exist %d %s", what, code, body, ghostCode, ghostBody)
	}
	return code, body
}

func TestAnOutsiderReadsNothingHidden(t *testing.T) {
	f0 := newFixture(t)
	for who, o := range outsiders(t, f0) {
		t.Run(who, func(t *testing.T) {
			f := confined(t)
			sweepGets(t, f, f.machine(t, "acme", everything...), outsiderToken(t, f, who), o.inside)
		})
	}
}

// outsiderToken signs the outsider's credential against this fixture's
// issuer.
func outsiderToken(t *testing.T, f *fixture, who string) string {
	t.Helper()
	return outsiders(t, f)[who].tok
}

func sweepGets(t *testing.T, f *fixture, owner, outsider string, inside bool) {
	t.Helper()
	sweepGetsOf(t, f, outsider, hide(t, f, owner, inside))
}

func sweepGetsOf(t *testing.T, f *fixture, outsider string, h hidden) {
	t.Helper()
	s := loadSpec(t)
	ops := legacyOps(s)
	defaults := map[string]string{"run": "missing", "channel": "C01PUBLIC", "project": "~", "permission": "runs:read", "q": "hello", "kind": "streams", "agent": h.agent, "names": "missing", "scope": "project", "file": "notes/missing.md", "path": h.workspaceFile, "revision": h.workspaceRevision, "repo": "acme/missing", "number": "1", "roots": "true", "model": "missing", "job": "naming"}
	defaults["tab"] = "terminal1"
	defaults["conflict"] = strings.Repeat("0", 64) + ".0"

	var keys []string
	for key := range ops {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		op := ops[key]
		if op.method != http.MethodGet || !strings.HasPrefix(op.path, "/api/") || op.path == "/api/events" {
			continue
		}
		outsider := outsider
		if strings.HasPrefix(op.path, "/api/connections/") {
			// Consent belongs to a person. A machine is refused before any
			// provider lookup, so use an outsider who can reach that boundary.
			tenant := "globex"
			if h.inside {
				tenant = "acme"
			}
			outsider = f.person(t, tenant, "00u-connection-outsider", "Outsider", "humagen-operators")
		}
		params := pathParams(op.path)
		all, required := queryParams(s, op)
		query := url.Values{}
		for _, name := range required {
			v, ok := defaults[name]
			if op.path == connectRoute && name == "kind" {
				v = "terminal"
			}
			if !ok {
				t.Errorf("%s requires %s, and the sweep has no value for it", key, name)
				continue
			}
			query.Set(name, v)
		}
		withQuery := func(path string, q url.Values) string {
			if len(q) == 0 {
				return path
			}
			return path + "?" + q.Encode()
		}

		// A project the outsider reads names nothing hidden, though its
		// allow list holds the hidden agent.
		if open, ok := h.openPath(op.path); ok {
			openQuery := query
			workspaceRead := op.path == "/api/threads/{id}/files/content" || op.path == "/api/threads/{id}/files/raw"
			if workspaceRead {
				openQuery = url.Values{"path": {"public.txt"}}
			}
			code, body := get(t, f, outsider, withQuery(open, openQuery))
			if workspaceRead && code != http.StatusOK {
				t.Errorf("public workspace file = %d %s", code, body)
			}
			if code >= 500 {
				t.Errorf("%s = %d %s", key, code, body)
			}
			if h.holds(body) {
				t.Errorf("%s shows an outsider what is hidden: %s", key, body)
			}
		}

		// In a private sweep, what names Field or what lives openly in it
		// is the outsider's to read, and holds nothing of the thread.
		if visible, ok := h.visiblePath(op.path); ok && len(params) > 0 {
			code, body := get(t, f, outsider, withQuery(visible, query))
			if code >= 500 {
				t.Errorf("%s = %d %s", key, code, body)
			}
			if h.holds(body) {
				t.Errorf("%s shows an outsider what is hidden: %s", key, body)
			}
			continue
		}
		if len(params) > 0 {
			if _, documents := op.schemas["404"]; !documents {
				t.Errorf("%s names an object and cannot answer 404 for one the caller may not see", key)
				continue
			}
			hiddenPath, ghostPath, swaps := op.path, op.path, map[string]string{}
			if slices.ContainsFunc(params, func(name string) bool { return h.unplaced(op.path, name) }) {
				continue
			}
			for _, name := range params {
				v, ok := h.value(op.path, name)
				if !ok {
					t.Errorf("%s: the sweep hides nothing for {%s}; add one to hide", key, name)
					continue
				}
				hiddenPath = strings.ReplaceAll(hiddenPath, "{"+name+"}", url.PathEscape(v))
				ghostPath = strings.ReplaceAll(ghostPath, "{"+name+"}", url.PathEscape(ghost(v)))
				swaps[v] = ghost(v)
			}
			if code, _ := sameAsNothing(t, f, outsider, key, withQuery(hiddenPath, query), withQuery(ghostPath, query), swaps); code != http.StatusNotFound {
				t.Errorf("%s answers an outsider %d for a hidden object, not 404", key, code)
			}
			continue
		}

		// A list holds nothing hidden.
		code, body := get(t, f, outsider, withQuery(op.path, query))
		if code >= 500 {
			t.Errorf("%s = %d %s", key, code, body)
		}
		if h.holds(body) {
			t.Errorf("%s shows an outsider what is hidden: %s", key, body)
		}
		// And a filter naming something hidden answers as one naming nothing.
		for _, name := range all {
			v, probe := h.probes()[name]
			if !probe {
				continue
			}
			hq, gq := url.Values{}, url.Values{}
			for k, vs := range query {
				hq[k], gq[k] = vs, vs
			}
			hq.Set(name, v)
			gq.Set(name, ghost(v))
			sameAsNothing(t, f, outsider, key+"?"+name, withQuery(op.path, hq), withQuery(op.path, gq), map[string]string{v: ghost(v)})
		}
	}
}

// send makes one request as tok and answers its status and body.
func send(t *testing.T, f *fixture, tok, method, path, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, f.srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

// An outsider changes nothing hidden, and learns nothing by trying: every
// operation in the contract that names an object and is not a read, sent
// against a hidden object, answers exactly as it does against one that does
// not exist, and so does one whose body names the hidden project. Afterwards
// every hidden object is as it was.
func TestAnOutsiderChangesNothingHidden(t *testing.T) {
	f0 := newFixture(t)
	for who, o := range outsiders(t, f0) {
		t.Run(who, func(t *testing.T) {
			f := confined(t)
			owner := f.machine(t, "acme", everything...)
			h := hide(t, f, owner, o.inside)
			sweepWrites(t, f, owner, outsiderToken(t, f, who), h)
		})
	}
}

func sweepWrites(t *testing.T, f *fixture, owner, outsider string, h hidden) {
	t.Helper()
	accounts, err := f.p.ConnectionAuth.Credentials(t.Context(), "acme", "00u-ana")
	if err != nil || len(accounts) != 1 {
		t.Fatalf("hidden OAuth accounts=%d, error=%v", len(accounts), err)
	}
	h.credentialID = accounts[0].ID
	defer func() {
		after, err := f.p.ConnectionAuth.Credentials(t.Context(), "acme", "00u-ana")
		if err != nil || len(after) != 1 || after[0].ID != h.credentialID {
			t.Error("an outsider changed the owner's credential", err)
		}
	}()
	s := loadSpec(t)
	norm := func(swaps map[string]string, v string) string {
		for real, g := range swaps {
			v = strings.ReplaceAll(v, real, g)
		}
		return timestamps.ReplaceAllString(v, "T")
	}
	same := func(what string, code int, body string, ghostCode int, ghostBody string, swaps map[string]string) {
		t.Helper()
		if code != ghostCode || norm(swaps, body) != norm(swaps, ghostBody) {
			t.Errorf("%s: a hidden object answers %d %s, and one that does not exist %d %s", what, code, body, ghostCode, ghostBody)
		}
	}
	var keys []string
	ops := legacyOps(s)
	for key, op := range ops {
		if op.method != http.MethodGet && strings.HasPrefix(op.path, "/api/") && len(pathParams(op.path)) > 0 {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		op := ops[key]
		params := pathParams(op.path)
		if slices.ContainsFunc(params, func(name string) bool { return h.unplaced(op.path, name) }) {
			continue
		}
		hiddenPath, ghostPath, swaps := op.path, op.path, map[string]string{}
		for _, name := range params {
			v, ok := h.value(op.path, name)
			if !ok {
				t.Errorf("%s: the sweep hides nothing for {%s}; add one to hide", key, name)
				continue
			}
			hiddenPath = strings.ReplaceAll(hiddenPath, "{"+name+"}", url.PathEscape(v))
			ghostPath = strings.ReplaceAll(ghostPath, "{"+name+"}", url.PathEscape(ghost(v)))
			swaps[v] = ghost(v)
		}
		body := "{}"
		if op.method == http.MethodDelete {
			body = ""
		}
		switch op.path {
		case "/api/me/tool-servers/review/{credential_id}":
			body = `{"name":"notion","url":"https://mcp.notion.com/mcp","oauth":"notion"}`
		case repositorySkillImportPath:
			body = fmt.Sprintf(`{"project":%q,"sha":%q,"hash":%q}`, projects.RootAddress, strings.Repeat("a", 40), "sha256:"+strings.Repeat("a", 64))
		case "/api/threads/{id}/files/content":
			switch op.method {
			case http.MethodDelete:
				query := url.Values{"path": {h.workspaceFile}, "revision": {h.workspaceRevision}}
				hiddenPath += "?" + query.Encode()
				ghostPath += "?" + query.Encode()
			case http.MethodPut:
				body = fmt.Sprintf(`{"path":%q,"content":"changed by an outsider","revision":%q}`, h.workspaceFile, h.workspaceRevision)
			}
		case "/api/threads/{id}/files/publish":
			body = fmt.Sprintf(`{"path":%q,"revision":%q}`, h.workspaceFile, h.workspaceRevision)
		}
		code, out := send(t, f, outsider, op.method, hiddenPath, body)
		ghostCode, ghostOut := send(t, f, outsider, op.method, ghostPath, body)
		same(key, code, out, ghostCode, ghostOut, swaps)
		if code >= 200 && code < 300 {
			t.Errorf("%s changed a hidden object for an outsider: %d %s", key, code, out)
		}
	}
	h.checkWorkspaceFile(t, f, owner)

	// A turn after the hidden run answers as one after a run that is not
	// there.
	{
		body := `{"agent":"helper","text":"probe","after":%q}`
		code, out := send(t, f, outsider, "POST", "/api/runs", fmt.Sprintf(body, h.run))
		ghostCode, ghostOut := send(t, f, outsider, "POST", "/api/runs", fmt.Sprintf(body, ghost(h.run)))
		same("POST /api/runs after the hidden run", code, out, ghostCode, ghostOut, map[string]string{h.run: ghost(h.run)})
	}
	if h.private {
		for _, path := range []string{"/api/runs/" + h.run, "/api/threads/" + h.thread, "/api/artifacts/" + h.artifact} {
			if code, out := get(t, f, owner, path); code != http.StatusOK {
				t.Errorf("after the sweep the owner reads %s as %d %s", path, code, out)
			}
		}
		_, th := get(t, f, owner, "/api/threads/"+h.thread)
		visibility := `"visibility":"private"`
		if h.restricted {
			visibility = `"visibility":"shared"`
		}
		if !strings.Contains(th, visibility) || strings.Contains(th, "svc-nonmember") {
			t.Errorf("after the sweep the private thread is %s", th)
		}
		for _, a := range kept(f.p.Alerts.Alerts("acme")) {
			if a.ID == h.alert && !a.Open() {
				t.Errorf("after the sweep the hidden alert was acknowledged by %s", a.AckedBy)
			}
		}
		return
	}

	// A body that names the hidden project answers as one naming a project
	// that is not there.
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/alert-rules", `{"name":"probe","kind":"run_failed","severity":"critical","project":%q}`},
		{"POST", "/api/runs", `{"agent":"helper","text":"probe","project":%q}`},
		{"POST", "/api/schedules", `{"name":"probe","expression":"0 3 * * *","agent":"helper","text":"probe","project":%q}`},
		{"POST", "/api/projects", `{"name":"probe","parent":%q}`},
		{"POST", "/api/threads", `{"project":%q,"visibility":"shared","text":"probe"}`},
	} {
		code, out := send(t, f, outsider, tc.method, tc.path, fmt.Sprintf(tc.body, h.project))
		ghostCode, ghostOut := send(t, f, outsider, tc.method, tc.path, fmt.Sprintf(tc.body, ghost(h.project)))
		same(tc.method+" "+tc.path+" naming the hidden project", code, out, ghostCode, ghostOut, map[string]string{h.project: ghost(h.project)})
	}

	// In the workspace, a body that names the hidden agent, in its own
	// spelling or another, answers as one naming an agent that is not there:
	// a client's default, list or bot, a project's lists, the workspace's
	// title agent, the agent a run or a schedule asks, a channel's default,
	// a limit's scope, an alert rule's agent and an eval's subject. And
	// saving the open client and the settings as the outsider reads them
	// keeps it.
	if h.inside {
		want(t, f, outsider, "POST", "/api/projects", `{"name":"Mine"}`, http.StatusCreated)
		settings := func(agent string) string {
			_, raw := get(t, f, outsider, "/api/settings")
			var st map[string]any
			if err := json.Unmarshal([]byte(raw), &st); err != nil {
				t.Fatal(err)
			}
			st["title_agent"] = agent
			out, _ := json.Marshal(st)
			return string(out)
		}
		open := func(field string) string {
			return strings.Replace(slackApp(h.open, "A01OPEN", slackMachine), `"default_agent":"helper"`, field, 1)
		}
		for _, tc := range []struct {
			method, path string
			body         func(agent string) string
		}{
			{"POST", "/api/clients", func(a string) string {
				return strings.Replace(slackApp("probe", "A01PROBE", "svc-probe"), `"default_agent":"helper"`, `"default_agent":"`+a+`"`, 1)
			}},
			{"PUT", "/api/clients/" + h.open, func(a string) string { return open(`"default_agent":"` + a + `"`) }},
			{"PUT", "/api/clients/" + h.open, func(a string) string { return open(`"agents":["mover","` + a + `"]`) }},
			{"PUT", "/api/clients/" + h.open, func(a string) string { return open(`"default_agent":"mover","bots":{"U0PROBE":"` + a + `"}`) }},
			{"PUT", "/api/projects/Mine/agents", func(a string) string { return `{"version":1,"enable":[],"allow":["` + a + `"]}` }},
			{"PUT", "/api/projects/Mine/agents", func(a string) string { return `{"version":1,"enable":["` + a + `"]}` }},
			{"PUT", "/api/projects/Mine/agents", func(a string) string { return `{"version":1,"enable":[],"default":"` + a + `"}` }},
			{"PUT", "/api/settings", settings},
			{"POST", "/api/runs", func(a string) string { return `{"agent":"` + a + `","text":"probe"}` }},
			{"POST", "/api/runs", func(a string) string { return `{"agent":"` + a + `","text":"probe","project":"Mine"}` }},
			{"POST", "/api/schedules", func(a string) string {
				return `{"name":"probe","expression":"0 3 * * *","agent":"` + a + `","text":"probe"}`
			}},
			{"POST", "/api/projects/Mine/channels", func(a string) string { return `{"name":"probe","default":"` + a + `"}` }},
			{"PUT", "/api/projects/Mine/channels/general", func(a string) string { return `{"version":1,"default":"` + a + `"}` }},
			{"PUT", "/api/policies", func(a string) string {
				return `{"scope":{"kind":"agent","name":"` + a + `"},"period":"day","max_runs":1}`
			}},
			{"POST", "/api/alert-rules", func(a string) string {
				return `{"name":"probe","kind":"run_failed","severity":"critical","agent":"` + a + `"}`
			}},
			{"POST", "/api/evals", func(a string) string {
				return `{"name":"probe","target":"agent","subject":"` + a + `","cases":[{"id":"c1","input":"hi","checks":[{"kind":"contains","value":"hi"}]}]}`
			}},
			{"POST", "/api/agents", func(a string) string {
				return `{"name":"probe","model":"offline","provider":"offline","system_prompt":"Probes.","access":{"spawn":["` + a + `"]}}`
			}},
			{"PUT", "/api/agents/" + h.openAgent, func(a string) string {
				return `{"spec":{"name":"mover","model":"offline","provider":"offline","system_prompt":"Moves.","access":{"spawn":["` + a + `"]}},"expected_rev":0}`
			}},
			{"PUT", "/api/agents/" + h.openAgent, func(a string) string {
				return `{"spec":{"name":"mover","model":"offline","provider":"offline","system_prompt":"Moves.","approvals":["tag_` + a + `"]},"expected_rev":0}`
			}},
			{"PUT", "/api/agents/" + h.openAgent + "/call-policy", func(a string) string { return `{"callers":"listed","allow":["` + a + `"]}` }},
			{"PUT", "/api/agents/" + h.openAgent + "/call-policy", func(a string) string {
				return `{"callers":"anyone","approval":"unlisted","trusted":["` + a + `"]}`
			}},
			{"POST", "/api/runs/" + h.openRun + "/calls", func(a string) string { return `{"key":"probe","agent":"` + a + `","text":"probe"}` }},
		} {
			for _, a := range []string{h.agent, strings.ToUpper(h.agent)} {
				code, out := send(t, f, outsider, tc.method, tc.path, tc.body(a))
				ghostCode, ghostOut := send(t, f, outsider, tc.method, tc.path, tc.body(ghost(a)))
				same(tc.method+" "+tc.path+" naming the hidden agent as "+a, code, out, ghostCode, ghostOut, map[string]string{a: ghost(a)})
				if code >= 200 && code < 300 {
					t.Errorf("%s %s naming the hidden agent as %s = %d %s", tc.method, tc.path, a, code, out)
				}
			}
		}
		_, read := get(t, f, outsider, "/api/clients/"+h.open)
		var c map[string]any
		if err := json.Unmarshal([]byte(read), &c); err != nil {
			t.Fatal(err)
		}
		saved, _ := json.Marshal(map[string]any{
			"name": c["name"], "surface": c["surface"], "identity": c["identity"], "default_agent": c["default_agent"],
			"agents": c["agents"], "bots": c["bots"], "slack": c["slack"], "github": c["github"], "home": c["home"], "enabled": c["enabled"],
		})
		if code, out := send(t, f, outsider, "PUT", "/api/clients/"+h.open, string(saved)); code != http.StatusOK || h.holds(out) {
			t.Errorf("the outsider's save of the open client as they read it = %d %s", code, out)
		}
		if code, out := send(t, f, outsider, "PUT", "/api/settings", settings("")); code != http.StatusOK || h.holds(out) {
			t.Errorf("the outsider's save of the settings as they read them = %d %s", code, out)
		}
		// And so does saving the open agent's spec and its call policy.
		_, history := get(t, f, outsider, "/api/agents/"+h.openAgent+"/history")
		var revs struct {
			Revisions []struct {
				Spec json.RawMessage `json:"spec"`
				Rev  int             `json:"rev"`
			} `json:"revisions"`
		}
		if err := json.Unmarshal([]byte(history), &revs); err != nil || len(revs.Revisions) == 0 {
			t.Fatalf("the open agent's history = %s (%v)", history, err)
		}
		latest := revs.Revisions[0]
		if code, out := send(t, f, outsider, "PUT", "/api/agents/"+h.openAgent, fmt.Sprintf(`{"spec":%s,"expected_rev":%d}`, latest.Spec, latest.Rev)); code != http.StatusOK || h.holds(out) {
			t.Errorf("the outsider's save of the open agent as they read it = %d %s", code, out)
		}
		_, raw := get(t, f, outsider, "/api/agents/"+h.openAgent+"/call-policy")
		var pol map[string]any
		if err := json.Unmarshal([]byte(raw), &pol); err != nil {
			t.Fatal(err)
		}
		polBody, _ := json.Marshal(map[string]any{
			"callers": pol["callers"], "allow": pol["allow"], "approval": pol["approval"], "trusted": pol["trusted"],
			"approvers": pol["approvers"], "self_approval": pol["self_approval"], "expires_seconds": pol["expires_seconds"],
		})
		if code, out := send(t, f, outsider, "PUT", "/api/agents/"+h.openAgent+"/call-policy", string(polBody)); code != http.StatusOK || h.holds(out) {
			t.Errorf("the outsider's save of the open agent's call policy as they read it = %d %s", code, out)
		}
		for path, want := range map[string][]string{
			"/api/clients/" + h.open:                       {`"default_agent":"` + h.agent + `"`, `"U0CANARY":"` + h.agent + `"`, `"project":"` + h.project + `"`},
			"/api/projects/" + h.openProject + "/agents":   {`"allow":["` + h.agent + `","mover"]`},
			"/api/projects/" + h.openProject + "/channels": {`"default":"` + h.agent + `","version":2`},
			"/api/settings":                                {`"title_agent":"` + h.agent + `"`},
			"/api/agents/" + h.openAgent + "/history":      {`"spawn":["` + h.agent + `"]`},
			"/api/agents/" + h.openAgent + "/call-policy":  {`"allow":["` + h.agent + `"]`, `"trusted":["` + h.agent + `"]`},
		} {
			_, body := get(t, f, owner, path)
			for _, w := range want {
				if !strings.Contains(body, w) {
					t.Errorf("after the sweep %s lacks %s: %s", path, w, body)
				}
			}
		}
	}

	// Every hidden object is as it was.
	for _, path := range []string{
		"/api/projects/" + h.project, "/api/agents/" + h.agent + "/history", "/api/evals/" + h.eval + "/runs",
		"/api/runs/" + h.run, "/api/threads/" + h.thread, "/api/artifacts/" + h.artifact,
		"/api/projects/" + h.project + "/channels",
	} {
		if code, out := get(t, f, owner, path); code != http.StatusOK {
			t.Errorf("after the sweep the owner reads %s as %d %s", path, code, out)
		}
	}
	for path, want := range map[string][]string{
		"/api/alert-rules":                         {`"name":"` + h.rule + `"`, "Rule " + marker},
		"/api/schedules":                           {`"name":"` + h.schedule + `"`, "Schedule " + marker},
		"/api/projects/" + h.project + "/channels": {`"name":"` + h.channel + `"`, "Channel " + marker},
		"/api/projects/" + h.project + "/members":  {`"who":"svc-acme"`},
		"/api/projects/" + h.project + "/inbox":    {"News " + marker},
	} {
		_, body := get(t, f, owner, path)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("after the sweep %s lacks %s: %s", path, w, body)
			}
		}
	}
	for _, a := range kept(f.p.Alerts.Alerts("acme")) {
		if a.ID == h.alert && !a.Open() {
			t.Errorf("after the sweep the hidden alert was acknowledged by %s", a.AckedBy)
		}
	}
	if h.background != "" {
		if w, err := f.p.Background.Get("acme", h.background); err != nil || w.State != background.Active {
			t.Errorf("after the sweep the hidden watch is %q: %v", w.State, err)
		}
	}
}

// The canary is an actual readable scratch file. An outsider's refused writes
// must leave both its contents and its optimistic revision unchanged.
func (h hidden) checkWorkspaceFile(t *testing.T, f *fixture, owner string) {
	t.Helper()
	query := url.Values{"path": {h.workspaceFile}}
	file := want(t, f, owner, http.MethodGet, "/api/threads/"+h.thread+"/files/content?"+query.Encode(), "", http.StatusOK)
	if file["path"] != h.workspaceFile || file["revision"] != h.workspaceRevision || file["content"] != "Plan "+marker+"." {
		t.Fatalf("hidden workspace file changed: %v", file)
	}
}

// An outsider's stream carries what they may see and nothing hidden: no
// event of a hidden run and no notice of a hidden inbox message, while their
// own run's events and their own notice arrive.
func TestAnOutsiderStreamCarriesNothingHidden(t *testing.T) {
	f0 := newFixture(t)
	for who, o := range outsiders(t, f0) {
		t.Run(who, func(t *testing.T) {
			f := confined(t)
			tenant := "globex"
			if o.inside {
				tenant = "acme"
			}
			sweepStream(t, f, f.machine(t, "acme", everything...), outsiderToken(t, f, who), o.inside, tenant)
		})
	}
}

// A private thread is its participants' alone. A member of its project who
// takes no part in it reads nothing of it (its runs, its file, the alert its
// run raised and the inbox message about that, by id or in any list,
// Field's own included), changes nothing of it, and their stream carries no
// notice of a message posted there and no event of the run it starts.
func TestAPrivateThreadIsItsParticipantsAlone(t *testing.T) {
	for _, part := range []string{"reads", "writes", "stream"} {
		t.Run(part, func(t *testing.T) {
			f := confined(t)
			owner := f.machine(t, "acme", everything...)
			h := hidePrivate(t, f, owner)
			member := outsiderToken(t, f, "a non-member")
			if code, out := get(t, f, member, "/api/projects/Field"); code != http.StatusOK || !strings.Contains(out, `"role":"member"`) {
				t.Fatalf("the outsider is not a member of Field: %d %s", code, out)
			}
			switch part {
			case "reads":
				sweepGetsOf(t, f, member, h)
			case "writes":
				sweepWrites(t, f, owner, member, h)
			case "stream":
				ana := f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
				streamOf(t, f, owner, member, "acme", h, func() string {
					out := want(t, f, ana, "POST", "/api/threads/"+h.thread+"/messages", `{"text":"@helper and the budget is `+marker+`?"}`, http.StatusCreated)
					runs, _ := out["runs"].([]any)
					if len(runs) != 1 {
						t.Fatalf("the post in the private thread started %v", out)
					}
					return runs[0].(map[string]any)["id"].(string)
				})
			}
		})
	}
}

func sweepStream(t *testing.T, f *fixture, owner, outsider string, inside bool, tenant string) {
	t.Helper()
	h := hide(t, f, owner, inside)
	streamOf(t, f, owner, outsider, tenant, h, func() string {
		// Hidden: a run of the hidden agent, and a file it published, which
		// raises an inbox message of its own kind.
		f.do(t, nil, "DELETE", "/api/policies?kind=agent&name="+h.agent, owner, "")
		_, run := f.do(t, nil, "POST", "/api/runs", owner, `{"agent":"`+h.agent+`","text":"Again `+marker+`.","project":"`+h.project+`"}`)
		hiddenRun, _ := run["id"].(string)
		if hiddenRun == "" {
			t.Fatalf("the hidden run did not start: %v", run)
		}
		if err := f.p.PutFile("acme", h.thread, "more-"+marker+".txt", "More "+marker+"."); err != nil {
			t.Fatal(err)
		}
		if _, err := f.p.Publish(t.Context(), platform.Publication{
			Tenant: "acme", Thread: h.thread, Run: h.run, Agent: h.agent, Project: h.project, By: "agent:" + h.agent, Path: "more-" + marker + ".txt",
		}); err != nil {
			t.Fatal(err)
		}
		return hiddenRun
	})
}

// streamOf reads the outsider's stream while work does something hidden, and
// returns the hidden run it started; then the outsider's own run and notice
// must arrive, and nothing hidden with them.
func streamOf(t *testing.T, f *fixture, owner, outsider, tenant string, h hidden, work func() string) {
	t.Helper()
	inside := h.inside

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+outsider)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()

	hiddenRun := work()
	// Visible: the outsider's own run, which sends its answer to their inbox.
	if !inside {
		f.do(t, nil, "POST", "/api/agents", outsider, helperSpec)
	} else {
		f.do(t, nil, "POST", "/api/agents", owner, helperSpec)
	}
	if res, out := f.do(t, nil, "POST", "/api/schedules", outsider, `{"name":"control","expression":"0 3 * * *","agent":"helper","text":"Report.","deliver":"inbox"}`); res.StatusCode != http.StatusCreated {
		t.Fatalf("control schedule = %d %v", res.StatusCode, out)
	}
	_, control := f.do(t, nil, "POST", "/api/schedules/control/run", outsider, "")
	controlRun, _ := control["id"].(string)

	var sawControl, sawNotice bool
	var grace <-chan time.Time
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	name := ""
	for {
		var line string
		var open bool
		select {
		case line, open = <-lines:
		case <-grace:
			open = false
		}
		if !open {
			break
		}
		if v, isName := strings.CutPrefix(line, "event: "); isName {
			name = v
			continue
		}
		data, isData := strings.CutPrefix(line, "data: ")
		if !isData {
			if line == "" {
				name = ""
			}
			continue
		}
		if h.holds(data) || strings.Contains(data, hiddenRun) {
			t.Errorf("the outsider's stream carried something hidden: %s", data)
		}
		var v map[string]any
		_ = json.Unmarshal([]byte(data), &v)
		switch name {
		case "inbox":
			// The hidden message is about a file; the outsider's is a result.
			if v["kind"] != "result" {
				t.Errorf("the outsider was told of a %v message", v["kind"])
			}
			sawNotice = true
		case "":
			if v["tenant"] != tenant {
				t.Errorf("the outsider's stream carried an event of %v", v["tenant"])
			}
			if v["run"] == controlRun && v["type"] == event.TypeCompleted {
				sawControl = true
			}
		}
		if sawControl && sawNotice && grace == nil {
			// Anything hidden that is still on its way has a moment to
			// arrive before the window closes.
			grace = time.After(300 * time.Millisecond)
		}
	}
	if !sawControl || !sawNotice {
		t.Fatalf("the outsider's own run (%v) or notice (%v) never arrived, so the sweep proves nothing", sawControl, sawNotice)
	}
}

func seedHiddenSetup(t *testing.T, f *fixture) string {
	t.Helper()
	who := auth.Principal{Tenant: "acme", Subject: "setup-owner", Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	project, err := f.p.PersonalProject(who)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := f.p.CreateAgentSetup(t.Context(), who, platform.AgentSetupPlan{Spec: wire.AgentSpec{Name: "setup-" + marker, Provider: "openai", Model: "gpt-4o-mini", SystemPrompt: "Private setup " + marker}, Project: project.Name})
	if err != nil || saved.Phase != "configured" {
		t.Fatalf("hidden setup=%+v,%v", saved, err)
	}
	return saved.Name
}

// kept is what a store read, for a test whose store cannot fail to read.
func kept[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
