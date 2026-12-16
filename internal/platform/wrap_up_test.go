package platform_test

import (
	"slices"
	"strings"
	"testing"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	github "github.com/urmzd/humagen-sdk/orchestration/connectors/github"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/runs"
)

// stepLimitedReviewer is a reviewStage whose reviewer has the tools given
// and a step limit of 2, scripted with script.
func stepLimitedReviewer(t *testing.T, tools []string, script ...[]sdktypes.Delta) (*platform.Platform, *github.Fake, *cast) {
	t.Helper()
	f := &fakes{}
	c := &cast{
		says:  map[string][][]sdktypes.Delta{"reviewer": script},
		tools: map[string][]string{"reviewer": tools},
		shape: map[string]func(*wire.AgentSpec){"reviewer": func(s *wire.AgentSpec) { s.MaxSteps = 2 }},
	}
	cfg := f.config()
	lookup := withLookup()
	cfg.Ext.Catalogs, cfg.Limits = lookup.Ext.Catalogs, lookup.Limits
	p, fake := reviewStageWith(t, f, c, cfg)
	return p, fake, c
}

// A reviewer still reading at its last step is told so and offered only
// submit_review, so it submits what it found before the limit instead of
// reaching it with every tool withheld. The review posts, opens by saying
// it stopped at the step limit, and the run completes with the forced
// answer that follows.
func TestAReviewerAtItsLastStepSubmitsAReview(t *testing.T) {
	p, fake, c := stepLimitedReviewer(t, []string{"lookup"},
		lookups(1, "")[0],
		submit("s1", "comment", map[string]any{"severity": "warning", "title": "Unawaited goroutine", "body": "send runs after Do returns.", "path": "retry.go", "line": 2}),
		say("I submitted the review at my step limit; I did not read the tests."),
	)

	run := askReview(t, p, "review-wrap-up")
	if run.Status != runs.Completed {
		t.Fatalf("run %s: %s", run.Status, run.Error)
	}
	turns := c.turns("reviewer")
	if len(turns) != 3 {
		t.Fatalf("the reviewer's model was asked %d times, want 2 steps and the forced answer", len(turns))
	}
	if !slices.Contains(turns[0].tools, "lookup") {
		t.Errorf("the first step offered %v, want lookup among them", turns[0].tools)
	}
	if !slices.Equal(turns[1].tools, []string{platform.ToolSubmitReview}) {
		t.Errorf("the last step offered %v, want only submit_review", turns[1].tools)
	}
	if sent := c.requests("reviewer"); !strings.Contains(sent[1], "This is your last step before your step limit") {
		t.Errorf("the last step did not carry the wrap-up instruction: %q", sent[1])
	}
	posted := fake.SubmittedReviews()
	if len(posted) != 1 || posted[0].Review.Event != "COMMENT" || !strings.Contains(posted[0].Review.Body, "This review stopped at its step limit.") {
		t.Fatalf("posted %+v, want one comment saying it stopped at the step limit", posted)
	}
	if run.Review == nil || !run.Review.Posted() || !run.Forced {
		t.Fatalf("the run keeps review %+v, forced %v; want the posted review and a forced answer", run.Review, run.Forced)
	}
}

// A review run that answers in text at its wrap-up step has not reviewed:
// the run fails, saying it stopped at its step limit, and Humagen posts its
// own short comment on the pull request saying so. The turn's result must
// say the answer was forced for that (humagen-sdk#288).
func TestAReviewerThatAnswersInTextAtItsLastStepGetsTheNotice(t *testing.T) {
	p, fake, _ := stepLimitedReviewer(t, []string{"lookup"},
		lookups(1, "")[0],
		say("I ran out of steps before I could review this."),
	)
	run := askReview(t, p, "review-wrap-up-text")
	if run.Status != runs.Failed || !strings.Contains(run.Error, "reached its step limit before it submitted one") {
		t.Fatalf("run %s: %q, want it failed at its step limit", run.Status, run.Error)
	}
	posted := fake.SubmittedReviews()
	if len(posted) != 1 || posted[0].Review.Event != "COMMENT" || !strings.Contains(posted[0].Review.Body, "stopped at its step limit") {
		t.Fatalf("posted %+v, want the host's step-limit comment", posted)
	}
}

// askReply starts a run on acme/site#7 that was not asked for a review, as
// a comment that names the agent would, and waits for it to end.
func askReply(t *testing.T, p *platform.Platform, id string) runs.Run {
	t.Helper()
	tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "reviewer", Origin: "github", Channel: "github://acme/site/pull/7?head_sha=" + reviewedHead, Text: "What does this change do?"})
	wire.SetShape(&tag, wire.ShapeReply)
	wire.SetGitHubHeadSHA(&tag, reviewedHead)
	wire.SetMeta(&tag, runs.MetaClient, "gh")
	r, err := p.Invoke(t.Context(), tag)
	if err != nil {
		t.Fatal(err)
	}
	return awaitEnded(t, p, r.ID)
}

// A reply run whose agent may start a review keeps every tool at its last
// step: submit_review alone would only be refused there until start_review
// runs, so it gets no wrap-up step.
func TestAReplyRunThatMayStartAReviewKeepsItsToolsAtItsLastStep(t *testing.T) {
	p, _, c := stepLimitedReviewer(t, []string{"lookup", platform.ToolStartReview},
		lookups(2, "It moves the send into a goroutine; I stopped at my step limit.")...,
	)
	run := askReply(t, p, "reply-wrap-up")
	if run.Status != runs.Completed {
		t.Fatalf("run %s: %s", run.Status, run.Error)
	}
	turns := c.turns("reviewer")
	if len(turns) != 3 {
		t.Fatalf("the model was asked %d times, want 2 steps and the forced answer", len(turns))
	}
	for _, want := range []string{"lookup", platform.ToolStartReview, platform.ToolSubmitReview} {
		if !slices.Contains(turns[1].tools, want) {
			t.Errorf("the last step offered %v, want %s among them", turns[1].tools, want)
		}
	}
	if sent := c.requests("reviewer"); strings.Contains(sent[1], "This is your last step before your step limit") {
		t.Error("the reply run's last step carried the wrap-up instruction")
	}
}

// A run not asked for a review is as it was before wrap-up steps: its last
// step keeps every tool and carries no wrap-up instruction, and only the
// call at the limit is forced.
func TestARunNotAskedForAReviewKeepsItsToolsAtItsLastStep(t *testing.T) {
	c := &cast{
		says:  map[string][][]sdktypes.Delta{"reader": lookups(2, "I stopped at my step limit after two files.")},
		tools: map[string][]string{"reader": {"lookup"}},
		shape: map[string]func(*wire.AgentSpec){"reader": func(s *wire.AgentSpec) { s.MaxSteps = 2 }},
	}
	p := stage(t, c, withLookup())
	r, err := p.Converse(t.Context(), tenant, platform.Turn{ID: "no-wrap-up", Agent: "reader", Text: "Read the files."})
	if err != nil {
		t.Fatal(err)
	}
	await(t, p, r.ID, runs.Completed)
	turns := c.turns("reader")
	if len(turns) != 3 {
		t.Fatalf("the model was asked %d times, want 2 steps and the forced answer", len(turns))
	}
	if !slices.Contains(turns[1].tools, "lookup") {
		t.Errorf("the last step offered %v, want lookup among them", turns[1].tools)
	}
	if sent := c.requests("reader"); strings.Contains(sent[1], "This is your last step before your step limit") {
		t.Error("the last step carried the wrap-up instruction")
	}
	if b := completedOf(t, p, r.ID); !b.Forced || strings.Contains(b.ForcedReason, "wrap-up") {
		t.Errorf("the completed event = %+v, want it forced by the call at the limit, not at a wrap-up step", b)
	}
}
