package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/people"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runctx"
	"github.com/urmzd/humagen/pkg/runs"
	runsettings "github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// alicePerson and bobPerson are the person IDs Alice's and Bob's primary
// sign-ins are bound to, so the workspace policy can name them.
const (
	alicePerson = "person:AAAAAAAAAAAAAAAAAAAAAAAAAA"
	bobPerson   = "person:BBBBBBBBBBBBBBBBBBBBBBBBBB"
)

// personalScheduleWorld is a workspace with primary sign-in where Alice and
// Bob each connected one account to a tool server the workspace allows,
// Alice approved its tools, and the agent brief is granted a person's own
// plugins. Each of them has a Personal project, and Launch is a shared one.
// The workspace policy makes Bob an operator, who may run schedules, and
// Alice whatever role a test names.
type personalScheduleWorld struct {
	p                        *Platform
	shared                   state.Store
	alice, bob, aliceID      string
	personal, bobsPersonal   string
	host                     personctx.ToolServer
	tenant, agent, sharedOne string
}

func newPersonalScheduleWorld(t *testing.T, aliceRole string) personalScheduleWorld {
	t.Helper()
	cfg, sign := projectTestConsent(t)
	client, _, _, _ := projectTestMCP(t)
	pol, err := auth.ParsePolicy("test", fmt.Sprintf("role viewer { allow read on * }\nrole operator extends viewer { allow write on runs, schedules, projects }\ngrant %s to subject %q\ngrant operator to subject %q\n", aliceRole, alicePerson, bobPerson))
	if err != nil {
		t.Fatal(err)
	}
	w := personalScheduleWorld{shared: state.NewMemory(), tenant: "acme", agent: "brief", sharedOne: "Launch", alice: alicePerson, bob: bobPerson}
	p, err := New(Config{Workspace: t.TempDir(), RequirePrimaryPerson: true, Policy: pol, Backends: Backends{Shared: w.shared}, ConnectionAuth: cfg, PersonalHTTP: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	w.p = p
	ctx := t.Context()
	for subject, id := range map[string]string{"alice": w.alice, "bob": w.bob} {
		if err := p.People.BindOffline(ctx, w.tenant, "https://primary.example", subject, id); err != nil {
			t.Fatal(err)
		}
	}
	enrollReviewAccounts(t, p, w.tenant, w.alice, sign, "work")
	enrollReviewAccounts(t, p, w.tenant, w.bob, sign, "bobs")
	creds, err := p.ConnectionAuth.Credentials(ctx, w.tenant, w.alice)
	if err != nil || len(creds) != 1 {
		t.Fatalf("Alice's credentials: %v, %v", creds, err)
	}
	w.aliceID = creds[0].ID
	if err := p.SetRunSettings(w.tenant, runsettings.Layer{Ceilings: runsettings.Ceilings{ToolServers: []string{"mcp.notion.com"}}}, nil); err != nil {
		t.Fatal(err)
	}
	who := person(w.tenant, w.alice)
	w.host = personctx.ToolServer{Name: "notes", OAuth: "notion", URL: namedMCP}
	if w.host.Tools, err = p.ReviewPersonTools(ctx, who, w.host, w.aliceID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPersonContext(ctx, who, personctx.Input{ToolServers: []personctx.ToolServer{w.host}}); err != nil {
		t.Fatal(err)
	}
	pr, err := p.PersonalProject(who)
	if err != nil {
		t.Fatal(err)
	}
	w.personal = pr.Name
	if pr, err = p.PersonalProject(person(w.tenant, w.bob)); err != nil {
		t.Fatal(err)
	}
	w.bobsPersonal = pr.Name
	if _, err := p.CreateProject(ctx, w.tenant, projects.Writer{By: w.alice}, ProjectInput{Name: w.sharedOne}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Agents.Create(ctx, w.tenant, wire.AgentSpec{Name: w.agent, Model: "offline", Provider: "offline", SystemPrompt: "Brief me.", Tools: []string{"person_tools"}}, "test"); err != nil {
		t.Fatal(err)
	}
	return w
}

// schedule is a weekday morning brief named name, filed in project and
// created by createdBy.
func (w personalScheduleWorld) schedule(name, project, createdBy string) cron.Schedule {
	return cron.Schedule{Name: name, Tenant: w.tenant, Agent: w.agent, Expression: "0 9 * * 1-5", Text: "Read my calendar and mail, and brief me.",
		Context: map[string]string{runs.MetaProject: project, "created_by": createdBy}}
}

// staticSchedules is a cron store that always holds the same schedules.
type staticSchedules []cron.Schedule

func (s staticSchedules) Schedules(context.Context) ([]cron.Schedule, error) { return s, nil }

// clockFires is the tick the SDK's cron connector publishes for sc's
// occurrence at 09:00 UTC on Thursday 2 January 2031, as the schedule clock
// hands it to the platform. The connector's clock is the test's.
func clockFires(t *testing.T, sc cron.Schedule) event.Envelope {
	t.Helper()
	due := time.Date(2031, 1, 2, 9, 0, 0, 0, time.UTC)
	now := due.Add(-30 * time.Second)
	conn, err := cron.New(cron.Config{Store: staticSchedules{sc}, Interval: -1, MaxCatchUp: 1, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	published := make(chan event.Envelope, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = conn.Ingest(ctx, func(_ context.Context, e event.Envelope) error {
			published <- e
			return nil
		})
	}()
	defer func() {
		cancel()
		<-done
	}()
	for start := time.Now(); !conn.Ingesting(); time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the connector never began ingesting")
		}
	}
	// The connector notes a schedule the first time it is shown it.
	if err := conn.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	now = due.Add(30 * time.Second)
	if err := conn.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-published:
		if a := wire.ActorOf(e); !a.Bot || a.User != "" {
			t.Fatalf("the connector's tick acts for %+v; want the schedule's bot", a)
		}
		return e
	default:
		t.Fatalf("the connector published no occurrence of %s", sc.Name)
	}
	return event.Envelope{}
}

// fired runs the clock's tick for the schedule named name through the
// platform's ingress and returns the one run it started.
func (w personalScheduleWorld) fired(t *testing.T, name string) runs.Run {
	t.Helper()
	sc, _, err := w.p.Schedules.Get(w.tenant, name)
	if err != nil {
		t.Fatal(err)
	}
	w.p.ingest(t.Context(), clockFires(t, sc))
	got := w.p.Runs.ForSchedule(w.tenant, name, 0, nil)
	if len(got) != 1 {
		t.Fatalf("the occurrence of %s started %d runs", name, len(got))
	}
	return got[0]
}

// toolsOf is what the person-tools group offers run's turn, from the context
// pinned at admission and the actor on its record, as a turn reads them. A
// group refused for want of a person's credential offers none.
func (w personalScheduleWorld) toolsOf(t *testing.T, run runs.Run) int {
	t.Helper()
	req := runtime.Request{Tenant: w.tenant, RunID: run.ID, Meta: wire.Meta(run.Tag())}
	req.Definition.Spec.Tools = []string{personToolsGrant}
	group, err := w.p.personalToolGroup(t.Context(), req, run.Actor, run.Parent != "")
	if errors.Is(err, mcptools.ErrNoPersonCredential) {
		return 0
	}
	var note interface{ ModelNote() string }
	if errors.As(err, &note) {
		return 0
	}
	if err != nil {
		t.Fatalf("run %s: %v", run.ID, err)
	}
	return len(group.Tools)
}

// With workspace.run.personal_accounts on, a schedule its owner wrote in
// their own Personal project acts for them on its clock: its run is a
// private session they alone read, it is pinned the IDs of their connected
// accounts and no one else's, and its turn is offered their account's
// tools. Only they answer what it asks.
func TestAPersonalScheduleRunsForItsOwnerWithTheirAccounts(t *testing.T) {
	w := newPersonalScheduleWorld(t, "operator")
	w.p.SetPersonalAccounts(w.tenant, true)
	if err := w.p.Schedules.Add(w.schedule("morning", w.personal, w.alice), About{CreatedAt: w.p.now()}); err != nil {
		t.Fatal(err)
	}
	run := w.fired(t, "morning")
	if personOf(run.Actor) != w.alice {
		t.Fatalf("the run acts for %+v; want Alice", run.Actor)
	}
	if run.Project != w.personal {
		t.Fatalf("the run is filed in %q; want her Personal project", run.Project)
	}
	th, err := w.p.Threads.Get(w.tenant, run.Thread)
	if err != nil {
		t.Fatal(err)
	}
	if th.Visibility != threads.Private || !slices.Equal(participantsOf(th), []string{w.alice}) || th.Project != w.personal || th.Session == nil || th.Session.Parent != ScheduleParent("morning") {
		t.Fatalf("the session = %+v; want a private one of the schedule's that only Alice reads", th)
	}
	pinned, _, err := runctx.Of(wire.Meta(run.Tag()))
	if err != nil {
		t.Fatal(err)
	}
	if pinned.Person != w.alice || !slices.Equal(pinned.Settings.Ceilings.Credentials, []string{w.aliceID}) {
		t.Fatalf("the pinned context is for %q with credentials %v; want Alice's account only", pinned.Person, pinned.Settings.Ceilings.Credentials)
	}
	if got := w.toolsOf(t, run); got != len(w.host.Tools) {
		t.Fatalf("the run is offered %d tools; want her %d", got, len(w.host.Tools))
	}
	if got := w.p.steeredFor(t.Context(), run); got != w.alice {
		t.Fatalf("the run's questions and approvals are answered by %q; want Alice alone", got)
	}

	// Her Run Now acts for her already (Schedules.Authored), and files in
	// the same kind of session as the clock's run.
	sc, author, err := w.p.Schedules.Authored(w.tenant, "morning")
	if err != nil || author != w.alice {
		t.Fatalf("the schedule's author = %q, %v", author, err)
	}
	now, err := w.p.Invoke(t.Context(), wire.NewEvent(wire.Raise{
		ID: "manual-morning", Tenant: w.tenant, Agent: sc.Agent, Origin: runs.OriginManual, Actor: PersonActor(w.alice), At: w.p.now(), Text: sc.Text,
		Context: map[string]string{wire.MetaCronSchedule: sc.Name, wire.MetaCronExpression: sc.Expression, runs.MetaProject: sc.Context[runs.MetaProject], "created_by": sc.Context["created_by"]},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if th, err := w.p.Threads.Get(w.tenant, now.Thread); err != nil || th.Visibility != threads.Private || !slices.Equal(participantsOf(th), []string{w.alice}) {
		t.Fatalf("Run Now's session = %+v, %v; want a private one only Alice reads", th, err)
	}
	if got := w.toolsOf(t, now); got != len(w.host.Tools) {
		t.Fatalf("Run Now is offered %d tools; want her %d", got, len(w.host.Tools))
	}
}

// Every other schedule keeps acting for nobody on its clock: in a
// workspace that has not opted in, in a shared project, one the platform
// file declares, one whose author is no longer active or holds no role that
// runs schedules, one someone else created, and one in a Personal project
// whose words are not its owner's. Each run is a shared session offered no
// one's accounts.
func TestOnlyItsOwnersPersonalScheduleActsForThemOnItsClock(t *testing.T) {
	for _, tc := range []struct {
		name, aliceRole string
		setup           func(t *testing.T, w personalScheduleWorld) string
	}{
		{"opt-in off", "operator", func(t *testing.T, w personalScheduleWorld) string {
			w.p.SetPersonalAccounts(w.tenant, false)
			if err := w.p.Schedules.Add(w.schedule("off", w.personal, w.alice), About{}); err != nil {
				t.Fatal(err)
			}
			return "off"
		}},
		{"a shared project", "operator", func(t *testing.T, w personalScheduleWorld) string {
			if err := w.p.Schedules.Add(w.schedule("launch", w.sharedOne, w.alice), About{}); err != nil {
				t.Fatal(err)
			}
			return "launch"
		}},
		{"declared by the platform file", "operator", func(t *testing.T, w personalScheduleWorld) string {
			if _, err := w.p.Schedules.Declare(w.schedule("filed", w.personal, w.alice), "", w.p.now()); err != nil {
				t.Fatal(err)
			}
			return "filed"
		}},
		{"an inactive author", "operator", func(t *testing.T, w personalScheduleWorld) string {
			if err := w.p.Schedules.Add(w.schedule("gone", w.personal, w.alice), About{}); err != nil {
				t.Fatal(err)
			}
			if err := people.DisableSignIn(t.Context(), w.shared, w.tenant, w.alice); err != nil {
				t.Fatal(err)
			}
			return "gone"
		}},
		{"an author with no role that runs schedules", "viewer", func(t *testing.T, w personalScheduleWorld) string {
			if err := w.p.Schedules.Add(w.schedule("viewer", w.personal, w.alice), About{}); err != nil {
				t.Fatal(err)
			}
			return "viewer"
		}},
		{"written by someone else", "operator", func(t *testing.T, w personalScheduleWorld) string {
			if err := w.p.Schedules.Add(w.schedule("bobs-words", w.personal, w.bob), About{}); err != nil {
				t.Fatal(err)
			}
			return "bobs-words"
		}},
		{"moved in without its words", "operator", func(t *testing.T, w personalScheduleWorld) string {
			// Bob wrote it in Launch. Alice moving it to her Personal project
			// without writing its text makes its words nobody's.
			if err := w.p.Schedules.Add(w.schedule("moved", w.sharedOne, w.bob), About{}); err != nil {
				t.Fatal(err)
			}
			if err := w.p.Schedules.Replace(w.schedule("moved", w.personal, w.bob), About{UpdatedBy: w.alice, UpdatedAt: w.p.now()}); err != nil {
				t.Fatal(err)
			}
			return "moved"
		}},
		{"moved in and rewritten, created by someone else", "operator", func(t *testing.T, w personalScheduleWorld) string {
			// Bob created it in Launch. Alice moves it to her Personal project
			// and rewrites it: its words are hers, but an edit keeps Bob as
			// its creator, to whom its answers go.
			if err := w.p.Schedules.Add(w.schedule("rewritten", w.sharedOne, w.bob), About{}); err != nil {
				t.Fatal(err)
			}
			hers := w.schedule("rewritten", w.personal, w.bob)
			hers.Text = "Brief me on my own day."
			if err := w.p.Schedules.Replace(hers, About{UpdatedBy: w.alice, UpdatedAt: w.p.now()}); err != nil {
				t.Fatal(err)
			}
			if _, author, err := w.p.Schedules.Authored(w.tenant, "rewritten"); err != nil || author != w.alice {
				t.Fatalf("the rewritten schedule's author = %q, %v; want Alice", author, err)
			}
			return "rewritten"
		}},
		{"another owner's Personal project", "operator", func(t *testing.T, w personalScheduleWorld) string {
			if err := w.p.Schedules.Add(w.schedule("bobs-project", w.bobsPersonal, w.alice), About{}); err != nil {
				t.Fatal(err)
			}
			return "bobs-project"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newPersonalScheduleWorld(t, tc.aliceRole)
			w.p.SetPersonalAccounts(w.tenant, true)
			name := tc.setup(t, w)
			run := w.fired(t, name)
			if person := personOf(run.Actor); person != "" {
				t.Fatalf("the run acts for %q; want nobody", person)
			}
			th, err := w.p.Threads.Get(w.tenant, run.Thread)
			if err != nil {
				t.Fatal(err)
			}
			if th.Visibility != threads.Shared {
				t.Fatalf("the session = %+v; want a shared one, as before", th)
			}
			if got := w.toolsOf(t, run); got != 0 {
				t.Fatalf("the run is offered %d account tools; want none", got)
			}
		})
	}
}

// A tick read before an edit carries the words, the project and the creator
// the schedule held then. Run against the schedule as it now reads, which is
// its owner's to run, any one of them changed alone makes the run act for
// nobody.
func TestAPersonalScheduleTickReadBeforeAnEditActsForNobody(t *testing.T) {
	for _, tc := range []struct {
		name string
		// recreate deletes the schedule and makes it again as after, in
		// place of an edit.
		recreate      bool
		before, after func(w personalScheduleWorld) cron.Schedule
	}{
		{"its words changed", false, func(w personalScheduleWorld) cron.Schedule {
			return w.schedule("edited", w.personal, w.alice)
		}, func(w personalScheduleWorld) cron.Schedule {
			sc := w.schedule("edited", w.personal, w.alice)
			sc.Text = "Brief me on my own day."
			return sc
		}},
		{"its project changed", false, func(w personalScheduleWorld) cron.Schedule {
			return w.schedule("edited", w.sharedOne, w.alice)
		}, func(w personalScheduleWorld) cron.Schedule {
			return w.schedule("edited", w.personal, w.alice)
		}},
		// Bob created it, and Alice moved it in and rewrote it: the tick
		// still names Bob as its creator, to whom its answer would go.
		// Alice deletes it and makes it again with the same words, now
		// hers alone.
		{"its creator changed", true, func(w personalScheduleWorld) cron.Schedule {
			return w.schedule("edited", w.personal, w.bob)
		}, func(w personalScheduleWorld) cron.Schedule {
			return w.schedule("edited", w.personal, w.alice)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newPersonalScheduleWorld(t, "operator")
			w.p.SetPersonalAccounts(w.tenant, true)
			before := tc.before(w)
			if err := w.p.Schedules.Add(before, About{}); err != nil {
				t.Fatal(err)
			}
			tick := clockFires(t, before)
			if tc.recreate {
				if err := w.p.Schedules.Remove(w.tenant, "edited"); err != nil {
					t.Fatal(err)
				}
				if err := w.p.Schedules.Add(tc.after(w), About{}); err != nil {
					t.Fatal(err)
				}
			} else if err := w.p.Schedules.Replace(tc.after(w), About{UpdatedBy: w.alice, UpdatedAt: w.p.now()}); err != nil {
				t.Fatal(err)
			}
			if e, err := w.p.Schedules.Entry(w.tenant, "edited"); err != nil || w.p.personalScheduleOwner(w.tenant, e) != w.alice {
				t.Fatalf("after Alice's edit the schedule is not hers to run: %v", err)
			}
			w.p.ingest(t.Context(), tick)
			got := w.p.Runs.ForSchedule(w.tenant, "edited", 0, nil)
			if len(got) != 1 || personOf(got[0].Actor) != "" {
				t.Fatalf("the stale tick's runs = %+v; want one acting for nobody", got)
			}
		})
	}
}

// An assignment's schedule is managed through its assignment, never as a
// person's own schedule.
func TestAnAssignmentsScheduleIsNoOnesPersonalSchedule(t *testing.T) {
	w := newPersonalScheduleWorld(t, "operator")
	w.p.SetPersonalAccounts(w.tenant, true)
	sc := w.schedule("standing", w.personal, w.alice)
	if got := w.p.personalScheduleOwner(w.tenant, ScheduleEntry{Schedule: sc}); got != w.alice {
		t.Fatalf("the plain schedule's owner = %q; want Alice", got)
	}
	sc.Context[metaAssignment] = "a-1"
	if got := w.p.personalScheduleOwner(w.tenant, ScheduleEntry{Schedule: sc}); got != "" {
		t.Fatalf("the assignment's schedule acts for %q; want nobody", got)
	}
}
