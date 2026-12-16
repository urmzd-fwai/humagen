package platform

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
)

func TestAgentMailboxConcurrentReplayAndTenantIsolation(t *testing.T) {
	st := state.NewMemory()
	open := func() *Platform { return &Platform{agentMail: state.NewTable[agentMailbox](st, "agent_mail")} }
	a, b := open(), open()
	var wg sync.WaitGroup
	for i := range 12 {
		for _, p := range []*Platform{a, b} {
			wg.Go(func() {
				if err := p.postAgentNote("acme", "recipient", agentNote{"from", "writer", fmt.Sprint(i), "note"}); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	if err := a.postAgentNote("acme", "recipient", agentNote{"from", "writer", "1", "changed"}); !errors.Is(err, call.ErrInvalid) {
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
