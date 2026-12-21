package platform_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
)

// otto is a second member of Vault, who reads by his own roles alone.
var otto = auth.Principal{Subject: "otto", Tenant: tenant, Kind: auth.User, Roles: []auth.Role{auth.Operator}}

// sharedSession is a session ada started in Vault, an account read by its
// members alone, and shared there, which opal and otto, members of Vault,
// read and post in. Its first answer has ended.
func sharedSession(t *testing.T, p *platform.Platform) platform.SessionView {
	t.Helper()
	if _, err := p.CreateProject(t.Context(), tenant, ada, platform.ProjectInput{Name: "Vault", Kind: projects.Account}); err != nil {
		t.Fatal(err)
	}
	seePeople(t, p, admin, operator, otto)
	workIn(t, p, "Vault", operator, otto)
	root, err := p.StartSession(t.Context(), admin, platform.SessionInput{Project: "Vault", Agent: "lead", Text: "Plan the Globex renewal"})
	if err != nil {
		t.Fatal(err)
	}
	sessionAnswers(t, p, admin, root.ID)
	preview, err := p.PreviewPlacement(t.Context(), admin, root.ID, "Vault", "general")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Share(t.Context(), admin, root.ID, platform.ThreadShare{PlacementToken: preview.Token}); err != nil {
		t.Fatal(err)
	}
	if !p.SeesSession(operator, root.ID) {
		t.Fatal("opal does not read the shared session")
	}
	return root
}

// sessionAnswers waits for every run of a session to end, and returns them.
func sessionAnswers(t *testing.T, p *platform.Platform, who auth.Principal, id string) []runs.Run {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		v, err := p.ReadSession(t.Context(), who, id, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		var out []runs.Run
		done := true
		for _, m := range v.Messages {
			if m.Run != nil {
				r := settle(t, p, m.Run.ID)
				out = append(out, r)
				done = done && r.Status.Terminal()
			}
		}
		if done && len(out) > 0 {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s has no answer", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A side thread is the person's who opened it, with one agent, and starts
// with what the session held. Nothing of it reaches the session or anyone
// else who reads the session: by id, in the session's view, children and
// links, in any listing, or in their inbox, until its starter posts back
// what they choose.
func TestASideThreadIsItsStartersAlone(t *testing.T) {
	p := start(t, call.Limits{})
	root := sharedSession(t, p)
	before, err := p.ReadSession(t.Context(), operator, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}

	side, err := p.OpenSideThread(t.Context(), admin, root.ID, platform.SideInput{Agent: "helper", Text: "Between us, is the price too low?"})
	if err != nil {
		t.Fatal(err)
	}
	th := side.Thread
	if !threads.Side(th) || th.Visibility != threads.Private || th.Session.Parent != root.ID || th.Fork == nil || th.Fork.SourceThread != root.ID || th.Project != "Vault" {
		t.Fatalf("the side thread is %+v", th)
	}
	for _, pt := range th.Participants {
		if pt.Kind == threads.Person && pt.Name != admin.Subject {
			t.Fatalf("%s takes part in ada's side thread", pt.Name)
		}
	}
	sideRuns := sessionAnswers(t, p, admin, side.ID)
	if len(sideRuns) != 1 || sideRuns[0].Agent != "helper" || sideRuns[0].Thread != side.ID {
		t.Fatalf("the side thread was answered by %+v", sideRuns)
	}
	// Its agent is sent the session as it stood, then the person's words.
	sent := wire.TextOf(sideRuns[0].Tag())
	if i, j := strings.Index(sent, "Plan the Globex renewal"), strings.Index(sent, "Between us, is the price too low?"); i < 0 || j < i {
		t.Fatalf("the side thread's agent was not sent the session before the message:\n%s", sent)
	}

	// opal reads nothing of it.
	if p.SeesSession(operator, side.ID) || p.SeesThread(operator, side.ID) {
		t.Fatal("opal sees ada's side thread")
	}
	if _, err := p.ReadSession(t.Context(), operator, side.ID, "", "", false); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("opal reading ada's side thread = %v", err)
	}
	if _, err := p.PostMessage(t.Context(), operator, side.ID, platform.MessageInput{Text: "let me in"}); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("opal posting in ada's side thread = %v", err)
	}
	if _, err := p.OpenSideThread(t.Context(), operator, side.ID, platform.SideInput{Text: "a side of a side"}); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("opal opening a side thread of ada's = %v", err)
	}
	for _, r := range sideRuns {
		if p.Seer(operator).Run(r) {
			t.Fatalf("opal reads the side thread's run %s", r.ID)
		}
	}
	after, err := p.ReadSession(t.Context(), operator, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Messages) != len(before.Messages) || len(after.Children) != 0 || len(after.Links) != 0 {
		t.Fatalf("the session shows opal a trace of the side thread: %d messages (was %d), children %+v, links %+v", len(after.Messages), len(before.Messages), after.Children, after.Links)
	}
	for _, list := range [][]platform.SessionSummary{
		kept2(p.ListSessions(t.Context(), operator, "", "", "", "")),
		kept2(p.ListSessions(t.Context(), operator, root.ID, "", "", "")),
		kept2(p.ListSessions(t.Context(), operator, "", "helper", "Vault", "")),
	} {
		if slices.ContainsFunc(list, func(s platform.SessionSummary) bool { return s.ID == side.ID }) {
			t.Fatalf("opal's session list holds ada's side thread: %+v", list)
		}
	}
	msgs, _, err := p.InboxPage(operator, inbox.Query{State: "all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Source.Thread == side.ID || strings.Contains(m.Subject, "price too low") {
			t.Fatalf("opal was told of ada's side thread: %+v", m)
		}
	}
	// The session ada reads lists it, for her alone, under its children.
	own, err := p.ReadSession(t.Context(), admin, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(own.Messages) != len(before.Messages) || !slices.ContainsFunc(own.Children, func(s platform.SessionSummary) bool { return s.ID == side.ID }) {
		t.Fatalf("ada's view of the session: %d messages (was %d), children %+v", len(own.Messages), len(before.Messages), own.Children)
	}

	// No one else is let in, and no one else is told of what is said there.
	for _, text := range []string{"@opal should see this", "@lead what do you think?"} {
		tagged := post(t, p, admin, side.ID, platform.MessageInput{Text: text})
		if len(tagged.Notified) != 0 || len(tagged.Runs) != 0 || len(tagged.Refused) != 1 || !strings.Contains(tagged.Refused[0].Refused, "side thread") {
			t.Fatalf("%q in the side thread did %+v", text, tagged)
		}
	}
	cur, _ := p.Threads.Get(tenant, side.ID)
	if _, err := p.SetParticipants(t.Context(), admin, side.ID, platform.ParticipantsUpdate{Version: cur.Version, Add: []threads.Participant{{Kind: threads.Person, Name: "opal"}}}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("adding opal to the side thread = %v", err)
	}
	if _, err := p.Share(t.Context(), admin, side.ID, platform.ThreadShare{Add: []string{"opal"}}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("sharing the side thread = %v", err)
	}
	if _, err := p.UpdateThread(t.Context(), admin, side.ID, platform.ThreadUpdate{Version: cur.Version, Title: cur.Title, Visibility: threads.Shared, Default: cur.Default}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("making the side thread shared = %v", err)
	}
	if _, err := p.StartSession(t.Context(), admin, platform.SessionInput{Parent: side.ID, Agent: "lead", Text: "@lead a child"}); !errors.Is(err, threads.ErrInvalid) {
		t.Fatalf("a child session of the side thread = %v", err)
	}
	if p.SeesSession(operator, side.ID) {
		t.Fatal("a refused change let opal in")
	}

	// A release always needs an owner-written summary.
	for _, raw := range []string{"", "  "} {
		if _, err := p.BringBackResult(t.Context(), admin, side.ID, platform.BringBackInput{Run: sideRuns[0].ID, Text: raw}); !errors.Is(err, platform.ErrForbidden) {
			t.Fatalf("released a private answer: %v", err)
		}
	}
	if _, err := p.BringBackResult(t.Context(), operator, side.ID, platform.BringBackInput{Run: sideRuns[0].ID, Text: "Another person's summary"}); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("another person released private work: %v", err)
	}

	// What ada posts back is all the session shows of it, and it names
	// nothing opal cannot open.
	back, err := p.BringBackResult(t.Context(), admin, side.ID, platform.BringBackInput{Run: sideRuns[0].ID, Text: "The price holds."})
	if err != nil {
		t.Fatal(err)
	}
	if back.Thread != root.ID || !strings.Contains(back.Text, "From a side thread with helper") || strings.Contains(back.Text, side.ID) || strings.Contains(back.Text, sideRuns[0].ID) {
		t.Fatalf("posted back %+v", back)
	}
	shown, err := p.ReadSession(t.Context(), operator, root.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Messages) != len(before.Messages)+1 || shown.Messages[len(shown.Messages)-1].Parts[0].Text != back.Text {
		t.Fatalf("opal does not read what ada posted back: %+v", shown.Messages)
	}
}

// Each reader's side threads are theirs: opal's is hidden from the others,
// ada, who started the session, included, and opal's is closed to opal herself
// once she no longer reads the session it came from.
func TestASideThreadFollowsItsStartersAccessToTheSession(t *testing.T) {
	p := start(t, call.Limits{})
	root := sharedSession(t, p)
	side, err := p.OpenSideThread(t.Context(), operator, root.ID, platform.SideInput{Text: "Just for me: summarize"})
	if err != nil {
		t.Fatal(err)
	}
	if side.Thread.Session.Agent != "lead" {
		t.Fatalf("a side thread naming no agent is with %q, not the session's", side.Thread.Session.Agent)
	}
	results := sessionAnswers(t, p, operator, side.ID)
	if p.Seer(admin).Ordinary().Place(platform.Place{Project: "Vault", Thread: side.ID}) || p.SeesSession(otto, side.ID) {
		t.Fatal("someone else reads opal's side thread by their own roles")
	}
	children, err := p.ListSessions(t.Context(), otto, root.ID, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(children, func(s platform.SessionSummary) bool { return s.ID == side.ID }) {
		t.Fatalf("otto's view lists opal's side thread: %+v", children)
	}

	pr, _ := p.Projects.Tree(tenant).Get("Vault")
	if _, err := p.Projects.Update(tenant, "Vault", pr.Version, ada, time.Now(), func(pr *projects.Project) error {
		pr.Members = slices.DeleteFunc(pr.Members, func(e projects.Entry) bool { return e.Who == operator.Subject })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if p.SeesSession(operator, side.ID) {
		t.Fatal("opal still reads her side thread after losing the session it came from")
	}
	if _, err := p.BringBackResult(t.Context(), operator, side.ID, platform.BringBackInput{Run: results[0].ID, Text: "Still here?"}); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("opal releasing after losing the session = %v", err)
	}
	if _, err := p.PostMessage(t.Context(), operator, side.ID, platform.MessageInput{Text: "still here?"}); !errors.Is(err, threads.ErrNotFound) && !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("opal posting after losing the session = %v", err)
	}
}

// Only a person opens a side thread, from a session they may post in.
func TestASideThreadIsOpenedByAPersonWhoPostsInTheSession(t *testing.T) {
	p := start(t, call.Limits{})
	root := sharedSession(t, p)
	machine := auth.Principal{Tenant: tenant, Subject: "svc-bot", Kind: auth.Machine, Roles: []auth.Role{auth.Admin}}
	if _, err := p.OpenSideThread(t.Context(), machine, root.ID, platform.SideInput{Text: "hello"}); !errors.Is(err, platform.ErrForbidden) {
		t.Fatalf("a machine opening a side thread = %v", err)
	}
	stranger := auth.Principal{Tenant: tenant, Subject: "sam", Kind: auth.User, Roles: []auth.Role{auth.Operator}}
	if _, err := p.OpenSideThread(t.Context(), stranger, root.ID, platform.SideInput{Text: "hello"}); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("someone who does not read the session opening a side thread = %v", err)
	}
	if _, err := p.OpenSideThread(t.Context(), admin, root.ID, platform.SideInput{Agent: "nobody", Text: "hello"}); err == nil {
		t.Fatal("a side thread opened with an agent that does not exist")
	}
}

func kept2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// What a side thread's agent writes to memory stays with its starter: the
// agent's and the project's memory are read only there, so nothing said in
// it is proposed where the session's other readers decide memory.
func TestASideThreadProposesNothingToSharedMemory(t *testing.T) {
	p := start(t, call.Limits{})
	root := sharedSession(t, p)
	side, err := p.OpenSideThread(t.Context(), admin, root.ID, platform.SideInput{Agent: "helper", Text: "Between us, the floor is 40"})
	if err != nil {
		t.Fatal(err)
	}
	run := sessionAnswers(t, p, admin, side.ID)[0]
	for _, m := range p.MemoryMounts(run) {
		if m.Tree.Kind != drive.PersonKind && !m.ReadOnly {
			t.Fatalf("a side thread's run may change %+v", m)
		}
	}
	root2, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root2.Close() }()
	target := drive.RootTarget(root2)
	installed, err := p.InstallMemory(t.Context(), run, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = target.WriteFile("project/memory/helper/notes/floor.md", []byte("The floor is 40."))
	_ = target.WriteFile("project/memory/@project/notes/floor.md", []byte("The floor is 40."))
	if _, err := p.FinishMemory(t.Context(), run, installed, target); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"helper", memory.ProjectOwner("Vault")} {
		held, err := p.Memory.List(tenant, owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range held {
			if n.By == run.ID {
				t.Fatalf("the side thread proposed %q to %s", n.Text, owner)
			}
		}
	}
}

// A turn that used its asker's private context goes into that person's own
// side thread, which is theirs alone, and into nobody else's, who is told why.
func TestASideThreadCarriesOnlyItsStartersOwnPrivateContext(t *testing.T) {
	p := start(t, call.Limits{})
	root := sharedSession(t, p)
	for _, r := range sessionAnswers(t, p, admin, root.ID) {
		if err := p.ContextFlags.Mark(tenant, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.OpenSideThread(t.Context(), admin, root.ID, platform.SideInput{Text: "mine"}); err != nil {
		t.Fatalf("ada's side thread from her own private turn: %v", err)
	}
	if _, err := p.OpenSideThread(t.Context(), operator, root.ID, platform.SideInput{Text: "theirs"}); !errors.Is(err, threads.ErrInvalid) || !strings.Contains(err.Error(), "another person's private context") {
		t.Fatalf("opal's side thread from ada's private turn = %v", err)
	}
}
