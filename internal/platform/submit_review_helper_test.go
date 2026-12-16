package platform

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/address"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	presentation "github.com/urmzd/humagen/internal/presentation/github"
	"github.com/urmzd/humagen/pkg/runs"
)

// submitArgs are report's verdict, summary and findings as a model passes
// them to submit_review.
func submitArgs(report presentation.ReviewReport) map[string]any {
	findings := []any{}
	for _, f := range report.Findings {
		finding := map[string]any{"severity": f.Severity, "title": f.Title, "body": f.Why, "suggestion": f.Suggestion}
		if strings.TrimSpace(f.Why) == "" {
			finding["body"] = "It needs a change."
		}
		if f.Location != nil {
			finding["path"], finding["line"] = f.Location.Path, f.Location.Line
		}
		findings = append(findings, finding)
	}
	return map[string]any{"verdict": report.Verdict, "summary": report.Summary, "findings": findings}
}

// submitAsTheModel submits report through the executor as a reviewer
// would, and corrects a refused approve the way it is told to: with the
// verdict the refusal names. It returns the refusal, if there was one.
func submitAsTheModel(t *testing.T, p *Platform, to reviewSubmitter, run runs.Run, report presentation.ReviewReport) (refusal string, err error) {
	t.Helper()
	return submitAsTheModelIn(context.Background(), p, to, run, report)
}

// submitAsTheModelIn is submitAsTheModel with the context of the tool call,
// such as one made at a turn's wrap-up step (atWrapUpStep).
func submitAsTheModelIn(ctx context.Context, p *Platform, to reviewSubmitter, run runs.Run, report presentation.ReviewReport) (refusal string, err error) {
	args := submitArgs(report)
	_, err = p.submitReview(ctx, to, run, args)
	if err != nil && strings.HasPrefix(err.Error(), "approve refused") {
		refusal = err.Error()
		args["verdict"] = "comment"
		if strings.Contains(refusal, "verdict request_changes") {
			args["verdict"] = "request_changes"
		}
		_, err = p.submitReview(ctx, to, run, args)
	}
	return refusal, err
}

// deliverAnswer delivers run's prose answer, as the runtime does when it
// ends: the sink posts an approval the run submitted, and nothing else.
func deliverAnswer(t *testing.T, p *Platform, peer interface {
	Deliver(context.Context, address.Address, event.Envelope) error
}, run runs.Run, target address.Address, at time.Time) error {
	t.Helper()
	done := reviewAppend(t, p, run, 1, at, event.Completed{Text: "Reviewed the change."})
	done.Channel = target.String()
	return peer.Deliver(t.Context(), target, done)
}
