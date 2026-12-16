package github_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/deliverystate"
	presentation "github.com/urmzd/humagen/internal/presentation/github"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/state"
)

// submitStepLimited submits report for a pull request whose policy, checks
// and author allow an approval, and returns what posted and the error.
func submitStepLimited(t *testing.T, report presentation.ReviewReport) ([]transport.FakeReview, error) {
	t.Helper()
	sha := strings.Repeat("e", 40)
	fake := github.NewFake()
	ref := transport.Ref{Owner: "acme", Repo: "repo", Number: 7}
	snapshot := transport.Context{Files: []transport.ContextFile{{Filename: "a.go", Patch: "@@ -1 +1 @@\n-old\n+new"}}}
	snapshot.Subject.Head.SHA = sha
	snapshot.Subject.State = "open"
	snapshot.Subject.User.Login, snapshot.Subject.User.ID = "octocat", 583231
	if err := fake.SeedContext(ref, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := fake.SeedCommitCheck("acme", "repo", sha, transport.CommitCheck{Kind: transport.CheckKindRun, Name: "test", Status: "completed", Conclusion: "success"}); err != nil {
		t.Fatal(err)
	}
	clean := github.ReviewGrant{Policy: presentation.ReviewPolicy{Approve: presentation.ApproveWhenClean}, Trusted: true, Author: "octocat", AuthorID: 583231}
	conn, err := github.New(github.Config{API: fake, Tenant: "tenant", Login: "humagen[bot]", AppID: 9001, AppLogin: appBotLogin, ApprovalClaims: state.NewMemory(), DeliveryState: deliverystate.NewMemory(), DeliveryScope: "s",
		ReviewPolicy: func(context.Context, transport.View) (github.ReviewGrant, error) { return clean, nil }})
	if err != nil {
		t.Fatal(err)
	}
	target := address.MustParse("github://acme/repo/pull/7").WithParam("head_sha", sha)
	_, err = conn.SubmitReview(t.Context(), transport.View{Tenant: "tenant", RunID: "run", Agent: "gatekeeper", Channel: target.String()}, report)
	return fake.SubmittedReviews(), err
}

// submittedApproval is an approving report as the submit_review tool makes
// one, with the findings given.
func submittedApproval(stepLimited bool, findings ...presentation.ReviewFinding) presentation.ReviewReport {
	return presentation.ReviewReport{Format: presentation.ReviewFormatV2, Submitted: true, Title: "Review", Verdict: "approve",
		Summary: "Inspected the change.", Findings: append([]presentation.ReviewFinding{}, findings...), StoppedAtStepLimit: stepLimited}
}

// A report the host marked as stopped at its step limit never approves,
// even when the grant, the checks and the author would let it: it read only
// part of the change. It opens by saying it stopped there.
func TestAStepLimitedReportNeverApproves(t *testing.T) {
	posted, err := submitStepLimited(t, submittedApproval(false))
	if err != nil || len(posted) != 1 || posted[0].Review.Event != "APPROVE" {
		t.Fatalf("the clean approval posted %+v, %v; want one APPROVE", posted, err)
	}
	posted, err = submitStepLimited(t, submittedApproval(true))
	if err != nil {
		t.Fatal(err)
	}
	if len(posted) != 1 || posted[0].Review.Event != "COMMENT" {
		t.Fatalf("the step-limited approval posted %+v, want one COMMENT", posted)
	}
	if !strings.Contains(posted[0].Review.Body, "This review stopped at its step limit.") {
		t.Errorf("the review does not say it stopped at its step limit:\n%s", posted[0].Review.Body)
	}
}

// An approve with a finding the policy blocks on is refused, so the agent
// submits again. A step-limited report has no step left to submit again
// in: it posts with verdict comment, and the must-fix finding asks for
// changes, as it does for any comment verdict.
func TestAStepLimitedBlockedApprovePostsInsteadOfBeingRefused(t *testing.T) {
	mustFix := presentation.ReviewFinding{ID: "f1", Severity: "error", Title: "Check input", Why: "Input is not validated.", Suggestion: "Validate it."}
	posted, err := submitStepLimited(t, submittedApproval(false, mustFix))
	var refused *github.ApproveRefused
	if !errors.As(err, &refused) || len(posted) != 0 {
		t.Fatalf("the blocked approval posted %+v, %v; want it refused", posted, err)
	}
	posted, err = submitStepLimited(t, submittedApproval(true, mustFix))
	if err != nil {
		t.Fatalf("the step-limited blocked approval: %v", err)
	}
	if len(posted) != 1 || posted[0].Review.Event != "REQUEST_CHANGES" {
		t.Fatalf("posted %+v, want one REQUEST_CHANGES", posted)
	}
}
