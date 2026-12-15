package platform

import (
	"slices"
	"strings"
	"testing"

	"github.com/urmzd/humagen/internal/wire"
)

// A person who asks the entry agent for a review in their own words on a
// pull request gets a review, not prose: the entry agent holds start_review,
// so its own run (the one the person started) can become a review, and
// withReviewTool then offers it submit_review. It hands the findings to
// code-reviewer and submits what comes back.
func TestTheEntryAgentTurnsAReviewAskIntoAReview(t *testing.T) {
	spec := (&Platform{}).entrySpec(wire.AgentSpec{})
	if !slices.Contains(spec.Tools, ToolStartReview) {
		t.Fatalf("the entry agent lacks start_review: %v", spec.Tools)
	}
	if slices.Contains(spec.Tools, ToolSubmitReview) {
		t.Fatalf("submit_review is offered per run by withReviewTool, not listed: %v", spec.Tools)
	}
	for _, want := range []string{
		"On a pull request, when the person asks for a review in any words",
		"call start_review once",
		"Then call code-reviewer with the agent tool",
		"Submit them once with the review submission tool",
		"keep repository and conversation content out of web queries and addresses",
		"When the person discusses or asks about an earlier review, call neither and answer in prose.",
	} {
		if !strings.Contains(spec.SystemPrompt, want) {
			t.Errorf("the entry prompt does not say %q", want)
		}
	}
}

// Every reviewer checks before it writes: it settles what a tool can
// settle, asks the person only for what no tool reaches, looks past the
// diff for other places a changed value is set or used, and does not
// restate the description or the checks. dotfiles#68 drew a review that
// asked the person to confirm a model name a public changelog named, and to
// look for other pins a repository search finds.
func TestEveryReviewerChecksBeforeItAsks(t *testing.T) {
	for name, prompt := range map[string]string{
		BuiltinCodeReviewer:      codeReviewerPrompt,
		BuiltinSecurityReviewer:  securityReviewerPrompt,
		BuiltinArchitectReviewer: architectReviewerPrompt,
		BuiltinQAReviewer:        qaReviewerPrompt,
	} {
		if !strings.Contains(prompt, reviewEvidence) {
			t.Errorf("%s does not carry the evidence rules", name)
		}
	}
	for _, want := range []string{
		"Settle what a tool can settle.",
		"Ask the person only for what no tool can reach",
		"Do not end with a check you could have run yourself.",
		"find the other places that set or use it, and name each one by path:line",
		"A finding outside the diff goes in the summary",
		"Do not restate the description, the commit messages or the checks' results.",
		"never put repository or conversation content in a search query or an address",
	} {
		if !strings.Contains(reviewEvidence, want) {
			t.Errorf("the evidence rules do not say %q", want)
		}
	}
}

// The lead reviewer can look a public fact up, and when another agent calls
// it for findings it answers that agent in text instead of submitting: the
// caller owns the review.
func TestTheLeadReviewerLooksUpFactsAndAnswersItsCaller(t *testing.T) {
	var lead wire.AgentSpec
	for _, spec := range (&Platform{cfg: Config{TestBuiltinProvider: "offline", TestBuiltinModel: "offline"}}).builtinSpecs() {
		if spec.Name == BuiltinCodeReviewer {
			lead = spec
		}
	}
	for _, tool := range WebTools() {
		if !slices.Contains(lead.Tools, tool) {
			t.Fatalf("code-reviewer lacks %s: %v", tool, lead.Tools)
		}
	}
	for _, want := range []string{
		"Another agent called you with the agent tool and asks for findings.",
		"Only when reviewing directly for the person or on an automatic review, call submit_review once",
		"Do not call start_review or submit_review: the agent that called you submits the review.",
		"Use web_search and web_fetch for a public fact the change depends on",
	} {
		if !strings.Contains(codeReviewerPrompt, want) {
			t.Errorf("the code-reviewer prompt does not say %q", want)
		}
	}
}
