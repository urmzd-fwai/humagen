package platform

import (
	"context"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	presentation "github.com/urmzd/humagen/internal/presentation/github"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/integrations/github"
)

// atWrapUpStep calls fn inside a submit_review call that the Humagen SDK
// makes at a turn's wrap-up step, on a runner built with the options the
// platform gives a run asked for a review: fn's context is the one a
// review submitted at that step runs with.
func atWrapUpStep(t *testing.T, fn func(ctx context.Context)) {
	t.Helper()
	object := sdktypes.ParameterSchema{Type: "object"}
	var marked, called bool
	submit := &sdktypes.ToolFunc{Def: sdktypes.ToolDef{Name: ToolSubmitReview, Description: "Submit the review.", Parameters: object}, Fn: func(ctx context.Context, _ map[string]any) (string, error) {
		called, marked = true, native.AtWrapUpStep(ctx)
		fn(ctx)
		return "submitted", nil
	}}
	lookup := &sdktypes.ToolFunc{Def: sdktypes.ToolDef{Name: "lookup", Description: "Read a file.", Parameters: object}, Fn: func(context.Context, map[string]any) (string, error) {
		return "package main", nil
	}}
	rev := native.Revision{Name: "reviewer", Version: "1.0.0", Spec: native.Spec{
		Name: "reviewer", Provider: native.ProviderOffline, Model: "scripted", SystemPrompt: "Review the change.",
		Tools: []string{"lookup", ToolSubmitReview}, MaxSteps: 2,
	}}
	review := runtime.Request{RunID: "r", Meta: map[string]string{wire.MetaAnswerShape: wire.ShapeReview}}
	review.Definition.Spec.Tools = rev.Spec.Tools
	opts := append(append(stepLimitOptions(), reviewWrapUpOptions(review)...), native.WithTools(native.StaticTools(lookup, submit)), native.WithScript(
		agenttest.ToolCallResponse("l0", "lookup", map[string]any{}),
		agenttest.ToolCallResponse("s1", ToolSubmitReview, map[string]any{}),
		agenttest.TextResponse("I submitted the review at my step limit."),
	))
	r, err := native.New(rev, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(t.Context(), native.Turn{Text: "Review the change."}, func(context.Context, event.Body) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !called || !marked {
		t.Fatalf("submit_review called %v at the wrap-up step %v, want both", called, marked)
	}
}

// A review submitted at the wrap-up step read only part of the change, so
// it never approves, whatever its verdict, the policy and the checks say,
// and it opens by saying it stopped at its step limit. The same review
// submitted at any other step approves.
func TestAReviewSubmittedAtTheWrapUpStepNeverApproves(t *testing.T) {
	if got := postedEvent(t, cleanApproval()); got != "APPROVE" {
		t.Fatalf("the clean review posted %s at an ordinary step, want APPROVE", got)
	}
	c := cleanApproval()
	c.atWrapUp = true
	review := postedReview(t, c)
	if review.Event != "COMMENT" {
		t.Errorf("the review submitted at the wrap-up step posted %s, want COMMENT", review.Event)
	}
	if !strings.Contains(review.Body, "This review stopped at its step limit.") {
		t.Errorf("the review does not say it stopped at its step limit:\n%s", review.Body)
	}
}

// The host's grant for a review submitted at the wrap-up step never
// approves, read alone: the report carries no step-limit mark here, so this
// is reviewGrant's own guard, apart from the submitter's.
func TestTheGrantForAReviewAtTheWrapUpStepNeverApproves(t *testing.T) {
	st := stageApproval(t, cleanApproval())
	view := transport.View{Tenant: "t", RunID: st.run.ID, Agent: "gatekeeper", Channel: st.target.String()}
	grant, err := st.p.reviewGrant(context.Background(), st.client, view)
	if err != nil || grant.Policy.Approve != presentation.ApproveWhenClean {
		t.Fatalf("the grant at an ordinary step = %+v, %v; want approve when clean", grant.Policy, err)
	}
	var atStep github.ReviewGrant
	atWrapUpStep(t, func(ctx context.Context) { atStep, err = st.p.reviewGrant(ctx, st.client, view) })
	if err != nil || atStep.Policy.Approve != wire.ReviewApproveNever {
		t.Fatalf("the grant at the wrap-up step = %+v, %v; want never", atStep.Policy, err)
	}
}

// An approve with a finding the policy blocks on is refused at an ordinary
// step, so the agent submits again. At the wrap-up step there is no step
// left to submit again in: the verdict becomes a comment and the review
// posts, so the run still ends with one. The must-fix finding still asks
// for changes, as it does for any comment verdict.
func TestABlockedApproveAtTheWrapUpStepPostsInsteadOfBeingRefused(t *testing.T) {
	c := cleanApproval()
	c.finding = "error"
	if _, refusal := postedReviewAndRefusal(t, c); !strings.Contains(refusal, "approve refused") {
		t.Fatalf("the blocked approve at an ordinary step was not refused: %q", refusal)
	}
	c.atWrapUp = true
	review, refusal := postedReviewAndRefusal(t, c)
	if refusal != "" {
		t.Fatalf("the blocked approve at the wrap-up step was refused: %s", refusal)
	}
	if review.Event == "APPROVE" || review.Event != "REQUEST_CHANGES" {
		t.Errorf("posted %s, want REQUEST_CHANGES: a comment verdict with a must-fix finding", review.Event)
	}
	if !strings.Contains(review.Body, "This review stopped at its step limit.") {
		t.Errorf("the review does not say it stopped at its step limit:\n%s", review.Body)
	}
}
