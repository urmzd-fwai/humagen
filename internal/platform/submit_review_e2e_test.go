package platform_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	github "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/runs"
)

const reviewedHead = "abababababababababababababababababababab"

// reviewStage is a platform whose GitHub client posts to a fake GitHub
// with one pull request, acme/site#7 at reviewedHead, and whose reviewer
// is a scripted model.
func reviewStage(t *testing.T, script ...[]sdktypes.Delta) (*platform.Platform, *github.Fake) {
	t.Helper()
	f := &fakes{}
	return reviewStageWith(t, f, &cast{says: map[string][][]sdktypes.Delta{"reviewer": script}}, f.config())
}

// reviewStageWith is reviewStage with the reviewer's cast and the
// platform's configuration given, built on f.
func reviewStageWith(t *testing.T, f *fakes, c *cast, cfg platform.Config) (*platform.Platform, *github.Fake) {
	t.Helper()
	p := stage(t, c, cfg)
	create(t, p, tenant, platform.ClientInput{
		Client: clients.Client{ID: "gh", Name: "GitHub", Surface: clients.GitHub, Enabled: true, Identity: clients.Identity{Owners: []string{"acme"}, Installation: "101"}, DefaultAgent: "reviewer", GitHub: &clients.GitHubOptions{Login: "humagen[bot]"}},
		Token:  clients.SecretInput{Value: "token-gh"}, SigningSecret: clients.SecretInput{Value: "secret-gh"},
	})
	fake := f.githubFor("token-gh")
	proof := github.Context{Files: []github.ContextFile{{Filename: "retry.go", Patch: "@@ -1,2 +1,3 @@\n package retry\n-func Do() {}\n+func Do() { go send() }\n+func send() {}"}}}
	proof.Subject.Head.SHA = reviewedHead
	proof.Subject.State = "open"
	proof.Subject.User.Login, proof.Subject.User.ID = "octocat", 583231
	if err := fake.SeedContext(github.Ref{Owner: "acme", Repo: "site", Number: 7}, proof); err != nil {
		t.Fatal(err)
	}
	return p, fake
}

// askReview starts a run asked for a review of acme/site#7 through the
// GitHub client, as an automatic review would, and waits for it to end.
func askReview(t *testing.T, p *platform.Platform, id string) runs.Run {
	t.Helper()
	tag := wire.NewEvent(wire.Raise{ID: id, Tenant: tenant, Agent: "reviewer", Origin: "github", Channel: "github://acme/site/pull/7?head_sha=" + reviewedHead, Text: "Review this pull request"})
	wire.SetShape(&tag, wire.ShapeReview)
	wire.SetGitHubHeadSHA(&tag, reviewedHead)
	wire.SetMeta(&tag, runs.MetaClient, "gh")
	r, err := p.Invoke(t.Context(), tag)
	if err != nil {
		t.Fatal(err)
	}
	return awaitEnded(t, p, r.ID)
}

// awaitEnded waits for a run to end, however it ends.
func awaitEnded(t *testing.T, p *platform.Platform, id string) runs.Run {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		r, err := p.Runs.Get(tenant, id)
		if err == nil && r.Status.Terminal() {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s did not end: %q %v", id, r.Status, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// submit is a model's submit_review call.
func submit(id, verdict string, findings ...map[string]any) []sdktypes.Delta {
	list := []any{}
	for _, f := range findings {
		list = append(list, f)
	}
	return agenttest.ToolCallResponse(id, platform.ToolSubmitReview, map[string]any{"verdict": verdict, "summary": "The retry sends from a goroutine nobody waits for.", "findings": list})
}

var leakedGoroutine = map[string]any{"severity": "error", "title": "Unawaited goroutine", "body": "send runs after Do returns, so a failure is lost.", "suggestion": "Wait for send, or return its error.", "path": "retry.go", "line": 2}

// submitResults are the results of the run's submit_review calls, in order.
func submitResults(t *testing.T, p *platform.Platform, id string) []event.ToolDone {
	t.Helper()
	var out []event.ToolDone
	for _, e := range kept(p.Journal.Events(tenant, []string{id})) {
		if done, ok := e.Data.(event.ToolDone); ok && done.Name == platform.ToolSubmitReview {
			out = append(out, done)
		}
	}
	return out
}

// The reviewer calls submit_review: an approve with a must-fix finding is
// refused with the reason and posts nothing; the corrected call posts
// exactly one review, with its finding as an inline comment, and answers
// with its address and id; the run index keeps it; and a replay of the call
// posts nothing more.
func TestTheReviewerSubmitsOneReviewThroughTheTool(t *testing.T) {
	p, fake := reviewStage(t,
		submit("s1", "approve", leakedGoroutine),
		submit("s2", "request_changes", leakedGoroutine),
		say("Asked for one change: wait for send."),
	)
	run := askReview(t, p, "review-tool")
	if run.Status != runs.Completed {
		t.Fatalf("run %s: %s", run.Status, run.Error)
	}
	results := submitResults(t, p, run.ID)
	if len(results) != 2 {
		t.Fatalf("submit_review results = %+v, want a refusal then a post", results)
	}
	if !strings.Contains(results[0].Error, "approve refused") || !strings.Contains(results[0].Error, "Must fix") {
		t.Fatalf("the approve was not refused with its reason: %+v", results[0])
	}
	var out struct {
		ReviewURL string `json:"review_url"`
		ID        int64  `json:"id"`
	}
	if results[1].Error != "" || json.Unmarshal([]byte(results[1].Result), &out) != nil || out.ID == 0 || !strings.Contains(out.ReviewURL, "acme/site/pull/7#pullrequestreview-") {
		t.Fatalf("the corrected call answered %+v", results[1])
	}
	posted := fake.SubmittedReviews()
	if len(posted) != 1 {
		t.Fatalf("posted %d reviews, want exactly 1: %+v", len(posted), posted)
	}
	review := posted[0].Review
	if review.Event != "REQUEST_CHANGES" || review.CommitID != reviewedHead || len(review.Comments) != 1 || review.Comments[0].Path != "retry.go" || review.Comments[0].Line != 2 {
		t.Fatalf("posted %+v, want a change request with one inline comment on retry.go:2", review)
	}
	kept := run.Review
	if kept == nil || kept.ID != out.ID || kept.URL != out.ReviewURL || kept.Event != "REQUEST_CHANGES" || kept.Repo != "acme/site" || kept.Number != 7 || len(kept.Findings) != 1 || kept.Findings[0].ID != "f1" {
		t.Fatalf("the run index keeps %+v", kept)
	}
	// A replay of the same call returns the same review and posts nothing.
	replay, _, err := p.UseTool(t.Context(), runRequest(t, p, run), platform.ToolSubmitReview, map[string]any{"verdict": "request_changes", "summary": "The retry sends from a goroutine nobody waits for.", "findings": []any{leakedGoroutine}})
	if err != nil || !strings.Contains(replay, out.ReviewURL) {
		t.Fatalf("replay answered %q, %v", replay, err)
	}
	if n := len(fake.SubmittedReviews()); n != 1 {
		t.Fatalf("a replay posted again: %d reviews", n)
	}
	// A second, different review is refused.
	if _, _, err := p.UseTool(t.Context(), runRequest(t, p, run), platform.ToolSubmitReview, map[string]any{"verdict": "comment", "summary": "Another look.", "findings": []any{}}); err == nil || !strings.Contains(err.Error(), "already submitted") {
		t.Fatalf("a second review: %v", err)
	}
	if n := len(fake.SubmittedReviews()); n != 1 {
		t.Fatalf("a second review posted: %d reviews", n)
	}
}

// A run asked for a review that answers without calling submit_review
// fails with the reason, and nothing is posted: its answer is never read as
// a review, even one written in the old format.
func TestARunThatNeverSubmitsItsReviewFails(t *testing.T) {
	p, fake := reviewStage(t, say(`{"format":"humagen.review.v2","title":"Review","verdict":"comment","summary":"Looks fine.","findings":[]}`))
	run := askReview(t, p, "review-no-tool")
	if run.Status != runs.Failed || !strings.Contains(run.Error, "did not submit one with submit_review") {
		t.Fatalf("run %s: %q, want it failed for no submitted review", run.Status, run.Error)
	}
	if n := len(fake.SubmittedReviews()); n != 0 {
		t.Fatalf("posted %d reviews from an answer", n)
	}
}

// runRequest is the request a turn of run is made with, for calling a tool
// the way the run's model would.
func runRequest(t *testing.T, p *platform.Platform, run runs.Run) runtime.Request {
	t.Helper()
	return runtime.Request{Tenant: run.Tenant, RunID: run.ID, Meta: wire.Meta(run.Tag())}
}
