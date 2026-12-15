package platform

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire/sessionstate"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/threads"
)

// A GitHub session opened before 2026-12-04, and its conversation, keep
// the ID its key had then (session.Key.LegacyID). Its key finds both, and
// opening the key continues it. A conversation under a LegacyID whose
// session is another key is not that key's.
func TestALegacySessionIsFoundByItsKey(t *testing.T) {
	ctx := t.Context()
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	// The session store on a state store this test writes the legacy rows to.
	rows := state.NewMemory()
	p.Sessions = sessionstate.New(rows)
	k := githubKey("t", githubPull, "reviewer", projects.Root, githubOwner)
	legacy := k.LegacyID()
	raw, err := json.Marshal(session.Record{ID: legacy, Key: k, Channel: "session://t/" + legacy, CreatedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Write(ctx, "agent-sessions", state.Create("t", "s:"+legacy, raw)); err != nil {
		t.Fatal(err)
	}
	identity := &threads.SessionIdentity{Agent: k.Agent, Parent: k.Parent, Label: k.Label}
	if _, err := p.Threads.Create("t", threads.Thread{ID: legacy, Project: projects.Root, Channel: runs.DefaultChannel, Title: githubPull, Visibility: threads.Private, Default: k.Agent, Agents: []string{k.Agent}, Session: identity}, time.Now()); err != nil {
		t.Fatal(err)
	}

	if th, err := p.threadAtKey(ctx, "t", k); err != nil || th.ID != legacy {
		t.Fatalf("conversation at the key = %s, %v; want %s", th.ID, err, legacy)
	}
	if rec, err := p.sessionAtKey(ctx, "t", k); err != nil || rec.ID != legacy {
		t.Fatalf("session at the key = %s, %v; want %s", rec.ID, err, legacy)
	}
	if rec, err := p.Sessions.Open(ctx, "t", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label}); err != nil || rec.ID != legacy {
		t.Fatalf("opened %s, %v; want the legacy session %s", rec.ID, err, legacy)
	}
	if _, err := p.Threads.Get("t", k.ID()); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("a conversation was made under the key's ID: %v", err)
	}

	other := githubKey("t", githubPull, "security", projects.Root, githubOwner)
	if _, err := p.Threads.Create("t", threads.Thread{ID: other.LegacyID(), Project: projects.Root, Channel: runs.DefaultChannel, Title: githubPull, Visibility: threads.Private, Default: k.Agent, Agents: []string{k.Agent}, Session: identity}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if th, err := p.threadAtKey(ctx, "t", other); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("conversation at another key = %s, %v; want none", th.ID, err)
	}
	if rec, err := p.sessionAtKey(ctx, "t", other); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("session at another key = %s, %v; want none", rec.ID, err)
	}
}

// A key whose session is under its ID, while a conversation of the key is
// under its LegacyID only, names the session under its ID: the lookup by
// key and an Open of the key decide by one rule, and do not split.
func TestALookupByKeyAndAnOpenNameOneSession(t *testing.T) {
	ctx := t.Context()
	p, err := New(Config{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	rows := state.NewMemory()
	p.Sessions = sessionstate.New(rows)
	k := githubKey("t", githubPull, "reviewer", projects.Root, githubOwner)
	for _, id := range []string{k.ID(), k.LegacyID()} {
		raw, err := json.Marshal(session.Record{ID: id, Key: k, Channel: "session://t/" + id, CreatedAt: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if err := rows.Write(ctx, "agent-sessions", state.Create("t", "s:"+id, raw)); err != nil {
			t.Fatal(err)
		}
	}
	identity := &threads.SessionIdentity{Agent: k.Agent, Parent: k.Parent, Label: k.Label}
	if _, err := p.Threads.Create("t", threads.Thread{ID: k.LegacyID(), Project: projects.Root, Channel: runs.DefaultChannel, Title: githubPull, Visibility: threads.Private, Default: k.Agent, Agents: []string{k.Agent}, Session: identity}, time.Now()); err != nil {
		t.Fatal(err)
	}
	rec, err := p.sessionAtKey(ctx, "t", k)
	if err != nil || rec.ID != k.ID() {
		t.Fatalf("session at the key = %s, %v; want %s", rec.ID, err, k.ID())
	}
	if opened, err := p.Sessions.Open(ctx, "t", session.Open{Parent: k.Parent, Agent: k.Agent, Label: k.Label}); err != nil || opened.ID != rec.ID {
		t.Fatalf("opened %s, %v; want %s", opened.ID, err, rec.ID)
	}
	if th, err := p.threadAtKey(ctx, "t", k); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("conversation at the key = %s, %v; want none under %s, not the legacy one", th.ID, err, k.ID())
	}
	if _, err := p.Threads.Create("t", threads.Thread{ID: k.ID(), Project: projects.Root, Channel: runs.DefaultChannel, Title: githubPull, Visibility: threads.Private, Default: k.Agent, Agents: []string{k.Agent}, Session: identity}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if th, err := p.threadAtKey(ctx, "t", k); err != nil || th.ID != rec.ID {
		t.Fatalf("conversation at the key = %s, %v; want %s", th.ID, err, rec.ID)
	}
}
