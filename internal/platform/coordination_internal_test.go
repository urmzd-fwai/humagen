package platform

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
	"github.com/urmzd/humagen/pkg/state/statetest"
)

func TestAgentMailboxConcurrentReplayAndTenantIsolation(t *testing.T) {
	st := state.NewMemory()
	open := func() *Platform { return &Platform{agentMail: state.NewTable[agentMailbox](st, "agent_mail")} }
	a, b := open(), open()
	var wg sync.WaitGroup
	for i := range 12 {
		for _, p := range []*Platform{a, b} {
			wg.Go(func() {
				if err := p.appendAgentNote("acme", "recipient", agentNote{"from", "writer", fmt.Sprint(i), "note"}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	if err := a.appendAgentNote("acme", "recipient", agentNote{"from", "writer", "1", "changed"}); !errors.Is(err, call.ErrInvalid) {
		t.Fatalf("conflicting replay: %v", err)
	}
	for _, tc := range []struct {
		tenant      string
		after, want int
	}{{"acme", 0, 8}, {"acme", 8, 4}, {"other", 0, 0}} {
		v, err := open().readAgentMail(t.Context(), runs.Run{Tenant: tc.tenant, ID: "recipient"}, runs.Run{}, coordinationRequest{Action: "read", After: tc.after})
		if err != nil {
			t.Fatal(err)
		}
		out := v.(map[string]any)
		if len(out["messages"].(agentMailbox)) != tc.want || out["after"] != tc.after+tc.want {
			t.Fatalf("page: %v", v)
		}
	}
}

func TestAgentMailboxPersistsRecipientPrivacyBeforePrivateText(t *testing.T) {
	st := state.NewMemory()
	fault := statetest.NewFaulty(st)
	index, err := runs.Open(fault)
	if err != nil {
		t.Fatal(err)
	}
	p := registryPlatform(t)
	t.Cleanup(func() { _ = p.Close() })
	p.Runs = index

	root := wire.NewEvent(wire.Raise{ID: "root", Tenant: "acme", Agent: "lead", Origin: runs.OriginAPI, Actor: PersonActor("ana"), At: time.Now()})
	child := func(key, agent string) event.Envelope {
		t.Helper()
		tag, err := call.New(root, call.Request{Key: key, Agent: agent, Text: "work", Mode: call.Delegate}, call.State{}, call.Limits{MaxDepth: 2, MaxFanOut: 2}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return tag
	}
	senderTag, targetTag := child("sender", "writer"), child("target", "reader")
	for _, tag := range []event.Envelope{root, senderTag, targetTag} {
		if err := p.Runs.Record(runtime.RunID(tag.Tenant, tag.ID), tag, 1); err != nil {
			t.Fatal(err)
		}
	}
	sender, _ := p.Runs.Get("acme", runtime.RunID("acme", senderTag.ID))
	target, _ := p.Runs.Get("acme", runtime.RunID("acme", targetTag.ID))

	if err := p.postAgentNote(sender, target, agentNote{From: sender.ID, Agent: sender.Agent, Call: "public", Text: "ordinary update"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := p.Runs.Get("acme", target.ID); got.UsesPrivateContext() {
		t.Fatal("public coordination marked its recipient private")
	}
	if err := p.Runs.MarkPrivateContext("acme", sender.ID); err != nil {
		t.Fatal(err)
	}
	fault.Fail(statetest.ErrInjected)
	private := agentNote{From: sender.ID, Agent: sender.Agent, Call: "private", Text: "private update"}
	if err := p.postAgentNote(sender, target, private); !errors.Is(err, statetest.ErrInjected) {
		t.Fatalf("privacy persistence failure: %v", err)
	}
	if item, err := p.agentMail.Lookup("acme", target.ID); err != nil || len(item.Value) != 1 {
		t.Fatalf("private note committed without durable classification: %v, %v", item.Value, err)
	}

	fault.Fail(nil)
	if err := p.postAgentNote(sender, target, private); err != nil {
		t.Fatal(err)
	}
	if person, private := p.privateTree("acme", target.ID); !private || person != "ana" {
		t.Fatalf("recipient private owner = %q, %v", person, private)
	}
	if item, err := p.agentMail.Lookup("acme", target.ID); err != nil || len(item.Value) != 2 || item.Value[1] != private {
		t.Fatalf("private note after classification: %v, %v", item.Value, err)
	}
}

func TestCoordinationRequiresAnAuthorizedEdge(t *testing.T) {
	p := registryPlatform(t)
	me := runs.Run{Tenant: "acme", ID: "me", Root: "root", Parent: "root", CallID: "1", Agent: "writer"}
	peer := runs.Run{Tenant: "acme", ID: "peer", Root: "root", Parent: "root", CallID: "2", Agent: "reader"}
	req := runtime.Request{Tenant: "acme", Definition: native.Revision{Spec: native.Spec{Name: "writer"}}}
	if p.relation(t.Context(), req, me, peer) != "" {
		t.Fatal("peer without spawn grant")
	}
	req.Definition.Spec.Access.Spawn = []string{"reader"}
	if p.relation(t.Context(), req, me, peer) != "peer" {
		t.Fatal("missing peer")
	}
	for _, change := range []func(*runs.Run){
		func(r *runs.Run) { r.Tenant = "other" }, func(r *runs.Run) { r.Root = "other" }, func(r *runs.Run) { r.Parent = "other" }, func(r *runs.Run) { r.CallID = "" }, func(r *runs.Run) { r.Project = "other" },
	} {
		other := peer
		change(&other)
		if p.relation(t.Context(), req, me, other) != "" {
			t.Errorf("unrelated run %v", other)
		}
	}
}
