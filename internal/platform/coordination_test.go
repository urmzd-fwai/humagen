package platform_test

import (
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/call"
	"github.com/urmzd/humagen/pkg/runs"
)

func coordinateStep(id string, args map[string]any) []sdktypes.Delta {
	return agenttest.ToolCallResponse(id, "agent_coordination", args)
}

func TestAgentProgressAndFollowup(t *testing.T) {
	const tag = "coord-follow"
	child := runtime.RunID(tenant, call.TagID(tag, "htu_"+runtime.RunID(tenant, tag)+"_1"))
	c := &cast{continues: true, spawn: map[string][]string{"lead": {"helper"}}, says: map[string][][]sdktypes.Delta{
		"lead": {
			tagging("helper", "initial brief"),
			coordinateStep("list", map[string]any{"action": "list"}),
			coordinateStep("read", map[string]any{"action": "read"}),
			agenttest.ToolCallResponse("again", platform.ToolAgent, map[string]any{"agent": "helper", "title": "Continue", "brief": "next step", "followup": child}),
			say("finished"),
		},
		"helper": {coordinateStep("progress", map[string]any{"action": "send", "target": "parent", "text": "progress update"}), say("first answer"), say("second answer")},
	}}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: tag, Agent: "lead", Text: "go"})
	if err != nil {
		t.Fatal(err)
	}
	lead := await(t, p, first.ID, runs.Completed)
	got := strings.Join(c.requests("lead"), " ")
	for _, want := range []string{"progress update", child, "second answer"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in lead requests: %.3000s", want, got[max(0, len(got)-3000):])
		}
	}
	if lead.Calls != 2 {
		t.Fatalf("calls %d", lead.Calls)
	}
	reqs := c.requests("helper")
	last := reqs[len(reqs)-1]
	for _, want := range []string{"initial brief", "first answer", "next step"} {
		if !strings.Contains(last, want) {
			t.Errorf("missing %q in followup", want)
		}
	}
}

func TestAgentInterruptsOnlyItsOwnChild(t *testing.T) {
	const tag = "coord-stop"
	child := runtime.RunID(tenant, call.TagID(tag, "htu_"+runtime.RunID(tenant, tag)+"_1"))
	c := &cast{spawn: map[string][]string{"lead": {"worker"}}, gates: map[string]chan struct{}{"worker": make(chan struct{})}, says: map[string][][]sdktypes.Delta{
		"lead": {
			handing("launch", "worker", "work"),
			coordinateStep("correct", map[string]any{"action": "send", "target": child, "text": "correction"}),
			coordinateStep("stop", map[string]any{"action": "stop", "target": child}),
			say("done"),
		},
		"worker": {say("never")},
	}}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: tag, Agent: "lead", Text: "go"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, first.ID, runs.Completed)
	got := strings.Join(c.requests("lead"), " ")
	for _, want := range []string{"queued", "stop requested"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got[max(0, len(got)-2000):])
		}
	}
	await(t, p, child, runs.Stopped)
}

func TestAuthorizedPeerCanSendButCannotStop(t *testing.T) {
	const tag = "coord-peer"
	target := runtime.RunID(tenant, call.TagID(tag, "htu_"+runtime.RunID(tenant, tag)+"_1"))
	c := &cast{
		spawn: map[string][]string{"lead": {"reader", "writer"}, "writer": {"reader"}},
		gates: map[string]chan struct{}{"reader": make(chan struct{})},
		says: map[string][][]sdktypes.Delta{
			"lead": {handing("start", "reader", "read notes"), tagging("writer", "share an update"), say("done")},
			"writer": {
				coordinateStep("peer-send", map[string]any{"action": "send", "target": target, "text": "changed requirement"}),
				coordinateStep("peer-stop", map[string]any{"action": "stop", "target": target}),
				say("sent"),
			},
			"reader": {coordinateStep("messages", map[string]any{"action": "wait"}), say("received")},
		},
	}
	p := stage(t, c, platform.Config{Limits: call.Limits{MaxDepth: 2, MaxFanOut: 4}})
	first, err := p.Converse(t.Context(), tenant, platform.Turn{ID: tag, Agent: "lead", Text: "go"})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, first.ID, runs.Completed)
	c.release("reader")
	await(t, p, target, runs.Completed)
	if !strings.Contains(strings.Join(c.requests("reader"), " "), "changed requirement") {
		t.Fatalf("no peer message, writer requests: %v", c.requests("writer"))
	}
}
