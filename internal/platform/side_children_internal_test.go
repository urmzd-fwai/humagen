package platform

import (
	"errors"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/toolprovider"
)

// A side thread opens no sessions of its own: an agent answering there
// cannot hand work to a child session, which would not be marked a side
// thread. And a run under a side thread, however deep, proposes nothing to
// shared memory.
func TestASideThreadsAgentOpensNoChildSession(t *testing.T) {
	browser, err := toolprovider.NewTool("browser_snapshot", "Read a page", nil)
	if err != nil {
		t.Fatal(err)
	}
	lookup, err := toolprovider.NewTool("lookup", "Read a note", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Workspace: t.TempDir(), Limits: call.Limits{MaxDepth: 3, MaxFanOut: 4}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	ctx := t.Context()
	who := auth.Principal{Tenant: "side-children", Subject: "owner", Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	p.SeePerson(who)
	for name, tools := range map[string][]toolprovider.Tool{"web": {browser, lookup}, "notes": {lookup}} {
		if _, err := p.ToolProviders.PutProvider(ctx, toolprovider.Provider{Tenant: who.Tenant, Name: name, Transport: toolprovider.TransportHTTP, Endpoint: "https://example.invalid/" + name}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ToolProviders.Accept(ctx, who.Tenant, name, 0, tools, who.Subject); err != nil {
			t.Fatal(err)
		}
	}
	for _, spec := range []wire.AgentSpec{
		{Name: "lead", Provider: "offline", Model: "offline", SystemPrompt: "Coordinate", Access: wire.Access{Spawn: []string{"helper"}}},
		{Name: "helper", Provider: "offline", Model: "offline", SystemPrompt: "Help"},
	} {
		if _, err = p.Agents.Create(ctx, who.Tenant, spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	root, err := p.StartSession(ctx, who, SessionInput{Agent: "lead", Text: "Inspect the service"})
	if err != nil {
		t.Fatal(err)
	}
	side, err := p.OpenSideThread(ctx, who, root.ID, SideInput{Agent: "lead", Text: "Between us"})
	if err != nil {
		t.Fatal(err)
	}
	var runID string
	for _, m := range side.Messages {
		if m.Run != nil {
			runID = m.Run.ID
		}
	}
	parent, err := p.Runs.Get(who.Tenant, runID)
	if err != nil {
		t.Fatal(err)
	}
	// The mixed browser grant is withheld even from a called agent.
	// A normal tool grant and the shared session's browser still work.
	req := runtime.Request{Tenant: who.Tenant, RunID: runID}
	if !p.sharedBrowserDenied(ctx, req, "mcp:web") || !p.sharedBrowserDenied(ctx, req, "mcp:web:write") || p.sharedBrowserDenied(ctx, req, "mcp:notes") {
		t.Fatal("side thread did not isolate the workspace browser")
	}
	req.Lineage.ParentRun, req.Lineage.Root, req.RunID = runID, runID, "child"
	if !p.sharedBrowserDenied(ctx, req, "mcp:web") {
		t.Fatal("a called agent reached the workspace browser")
	}
	req = runtime.Request{Tenant: who.Tenant, Meta: map[string]string{runs.MetaThread: root.ID}}
	if p.sharedBrowserDenied(ctx, req, "mcp:web") {
		t.Fatal("workspace browser withheld from the parent")
	}
	record, err := p.Sessions.Get(ctx, who.Tenant, side.ID)
	if err != nil {
		t.Fatal(err)
	}
	child, err := p.Sessions.Open(ctx, who.Tenant, session.Open{Parent: side.ID, Agent: "helper", Label: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.startSessionChild(ctx, runtime.Input{Trigger: parent.Tag(), Run: parent.ID, Session: &record}, runtime.SessionCall{ID: "side-call", Agent: "helper", Text: "CHILD-SECRET-77", Session: child}); !errors.Is(err, call.ErrInvalid) {
		t.Fatalf("a child session under a side thread = %v", err)
	}
	if _, err := p.Threads.Get(who.Tenant, child.ID); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("the refused child left a record: %v", err)
	}

	// Defence in depth: a session under a side thread, made some other
	// way, is confined as the side thread is.
	under := threads.Thread{ID: child.ID, Project: side.Thread.Project, Channel: side.Thread.Channel, Visibility: threads.Private, CreatedBy: who.Subject, Default: "helper", Agents: []string{"helper"}, Session: &threads.SessionIdentity{Agent: "helper", Parent: side.ID}}
	if _, err := p.Threads.Create(who.Tenant, under, time.Now()); err != nil {
		t.Fatal(err)
	}
	tag := wire.NewEvent(wire.Raise{ID: "under-side", Tenant: who.Tenant, Agent: "helper", Origin: runs.OriginAPI, Text: "CHILD-SECRET-77", Actor: ActorOf(who), Context: map[string]string{runs.MetaProject: under.Project, runs.MetaThread: under.ID}, At: time.Now()})
	id := runtime.RunID(who.Tenant, "under-side")
	if err := p.Runs.Record(id, tag, 1); err != nil {
		t.Fatal(err)
	}
	run, err := p.Runs.Get(who.Tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	if run.Thread != under.ID || !p.memoryConfined(run) {
		t.Fatalf("a run under a side thread (%s) is not confined", run.Thread)
	}
	for _, m := range p.MemoryMounts(run) {
		if m.Tree.Person == "" && !m.ReadOnly {
			t.Fatalf("a run under a side thread may change %+v", m)
		}
	}
}
