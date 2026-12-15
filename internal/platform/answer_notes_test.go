package platform_test

import (
	"testing"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/durable/ledger"
	dqueue "github.com/urmzd/humagen-sdk/durable/queue"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/event"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/callpolicy"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/state"
)

// A call the callee holds for a person is approved through an api process,
// which runs no turns, and the run resumes on a worker: the worker reads the
// approval from the store both share, and the call goes through. Kept in the
// answering process's memory, the worker would refuse it as never approved.
func TestAnApprovalTakenOnOneProcessLetsTheCallGoThroughOnAnother(t *testing.T) {
	s := shared{state: state.NewMemory(), agents: wire.NewMemoryAgents(), ledger: ledger.NewMemory(), queue: dqueue.NewMemory(), bus: bus.NewMemory()}
	c := &cast{continues: true,
		says: map[string][][]sdktypes.Delta{
			"lead":   {tagging("helper", "Check the build."), say("Done.")},
			"helper": {say("Checked.")},
		},
		spawn: map[string][]string{"lead": {"helper"}},
	}
	limits := call.Limits{MaxDepth: 2, MaxFanOut: 4}
	workerCfg := s.config(platform.RoleWorker)
	workerCfg.Limits = limits
	stage(t, c, workerCfg)
	apiCfg := s.config(platform.RoleAPI)
	apiCfg.Limits = limits
	api, _ := runningWith(t, apiCfg)
	setPolicy(t, api, "helper", callpolicy.Policy{Callers: callpolicy.Anyone, Approval: callpolicy.Always, Approvers: []string{"role:manager"}})

	first, err := api.Converse(t.Context(), tenant, platform.Turn{ID: "api-across", Agent: "lead", Text: "Go", Actor: event.Actor{ID: admin.Subject}})
	if err != nil {
		t.Fatal(err)
	}
	m := questionFor(t, api, first.ID)
	if _, err := api.AnswerQuestion(t.Context(), mo, first.ID, m.Parts[0].Question.ID, platform.QuestionAnswer{Action: platform.ActApprove}); err != nil {
		t.Fatal(err)
	}
	done := await(t, api, first.ID, runs.Completed)
	if child := called(t, api, done.ID, "helper", runs.Completed); child.Answer != "Checked." {
		t.Fatalf("helper answered %q", child.Answer)
	}
}
