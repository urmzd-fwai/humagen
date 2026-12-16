package platform

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/address"
	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	presentation "github.com/urmzd/humagen/internal/presentation/github"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/runs"
)

// ToolSubmitReview is how a run reviews: one call with the verdict, the
// summary and the findings, which the host posts as the pull request's
// review and keeps on the run's record (runs.Review). It replaced the
// review an agent wrote as JSON in its answer (internal/legacy keeps that
// readable).
//
// The tool is versioned on its own: a run pins its agent's definition, so
// an old call is read with the schema it was made with. A compatible change
// revises this schema; an incompatible one names a new tool.
const ToolSubmitReview = "submit_review"

// The bounds on a submitted review, in characters, as the old format's.
const (
	maxReviewFindings = 100
	maxReviewSummary  = 1500
	maxFindingTitle   = 150
	maxFindingBody    = 600
	maxFindingAdvice  = 600
	maxFindingPath    = 400
)

// submitReviewDef is the tool as a model sees it.
var submitReviewDef = sdktypes.ToolDef{
	Name: ToolSubmitReview,
	Description: "Submit your review of the pull request. Call it exactly once, when you have finished reviewing; Humagen posts it as the pull request's review, " +
		"with each finding that has a path and a line of the diff as an inline comment, and answers with {review_url, id}. " +
		"Humagen chooses the GitHub event from your verdict, this agent's review policy and the checks it reads itself. " +
		"An approve the policy does not allow is refused with the reason, and nothing is posted: read it and submit again with another verdict. " +
		"After it, answer in one or two plain sentences; do not repeat the review.",
	Parameters: sdktypes.ParameterSchema{
		Type:     "object",
		Required: []string{"verdict", "summary", "findings"},
		Properties: map[string]sdktypes.PropertyDef{
			"verdict": {Type: "string", Enum: []string{"approve", "comment", "request_changes"}, Description: "approve when the review is complete and nothing blocks merging; request_changes when something must change; comment otherwise."},
			"summary": {Type: "string", Description: "One to three sentences: what the change does and what you found. Humagen writes the verdict line and the counts. At most 1500 characters."},
			"findings": {Type: "array", Description: "What you found, at most 100. Empty for a clean review.", Items: &sdktypes.PropertyDef{
				Type:     "object",
				Required: []string{"severity", "title", "body"},
				Properties: map[string]sdktypes.PropertyDef{
					"severity":   {Type: "string", Enum: []string{"error", "warning", "info"}, Description: "error: must fix before merging; warning: should fix; info: a note."},
					"title":      {Type: "string", Description: "A short phrase, at most 150 characters."},
					"body":       {Type: "string", Description: "One or two sentences: what goes wrong and why it matters. At most 600 characters."},
					"suggestion": {Type: "string", Description: "One sentence: what to do. At most 600 characters."},
					"path":       {Type: "string", Description: "The file, as the diff names it. Give it with line only for a line in the reviewed diff."},
					"line":       {Type: "integer", Description: "The line in the file at the reviewed commit (side RIGHT), or before it (side LEFT)."},
					"side":       {Type: "string", Enum: []string{"LEFT", "RIGHT"}, Description: "RIGHT (the default) for the new code, LEFT for removed code."},
				},
			}},
		},
	},
}

// withReviewTool offers submit_review to the turn of a run that reviews:
// one asked for a review (answer_shape review), and one whose agent may
// start one (start_review). Any agent may be the one an automatic review
// asks, so a run asked for a review is offered the tool whatever its
// agent lists. A run another run called answers its caller, not the pull
// request, and is offered nothing here.
func (p *Platform) withReviewTool(req runtime.Request) runtime.Request {
	tools := req.Definition.Spec.Tools
	if slices.Contains(tools, ToolSubmitReview) || req.RunID == "" {
		return req
	}
	asked := req.Meta[wire.MetaAnswerShape] == wire.ShapeReview || slices.Contains(tools, ToolStartReview)
	if !asked {
		return req
	}
	if run, err := p.Runs.Get(req.Tenant, req.RunID); err != nil || run.Parent != "" {
		return req
	}
	req.Definition.Spec.Tools = append(slices.Clone(tools), ToolSubmitReview)
	return req
}

// submitReviewArgs are the tool's arguments.
type submitReviewArgs struct {
	Verdict  string `json:"verdict"`
	Summary  string `json:"summary"`
	Findings []struct {
		Severity   string `json:"severity"`
		Title      string `json:"title"`
		Body       string `json:"body"`
		Suggestion string `json:"suggestion"`
		Path       string `json:"path"`
		Line       int    `json:"line"`
		Side       string `json:"side"`
	} `json:"findings"`
}

// submitReviewResult is what a call answers with.
type submitReviewResult struct {
	ReviewURL string `json:"review_url"`
	ID        int64  `json:"id"`
	// Event is the GitHub event the review was posted with, and Note says
	// why it is not the verdict's.
	Event string `json:"event,omitempty"`
	Note  string `json:"note,omitempty"`
	// DroppedComments are the findings, as path:line, whose inline comment
	// GitHub would not place on the diff; the review's body lists them.
	DroppedComments []string `json:"dropped_comments,omitempty"`
}

// reviewSubmitter is a GitHub client's connector, which posts a review.
type reviewSubmitter interface {
	SubmitReview(ctx context.Context, v transport.View, report presentation.ReviewReport) (github.Submitted, error)
}

// readSubmitReview checks a call's arguments and returns the review they
// make, with the host's finding ids, and the digest that names them.
func readSubmitReview(args map[string]any) (runs.Review, string, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return runs.Review{}, "", err
	}
	var in submitReviewArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return runs.Review{}, "", fmt.Errorf("the arguments do not match the tool's schema: %v", err)
	}
	switch in.Verdict {
	case "approve", "comment", "request_changes":
	default:
		return runs.Review{}, "", fmt.Errorf("verdict must be approve, comment or request_changes")
	}
	if strings.TrimSpace(in.Summary) == "" || len([]rune(in.Summary)) > maxReviewSummary {
		return runs.Review{}, "", fmt.Errorf("summary is required, at most %d characters", maxReviewSummary)
	}
	if len(in.Findings) > maxReviewFindings {
		return runs.Review{}, "", fmt.Errorf("at most %d findings", maxReviewFindings)
	}
	r := runs.Review{Verdict: in.Verdict, Summary: in.Summary, Findings: []runs.ReviewFinding{}}
	for i, f := range in.Findings {
		n := i + 1
		if _, ok := map[string]bool{"error": true, "warning": true, "info": true}[f.Severity]; !ok {
			return runs.Review{}, "", fmt.Errorf("finding %d: severity must be error, warning or info", n)
		}
		for _, field := range []struct {
			name, text string
			max        int
			required   bool
		}{{"title", f.Title, maxFindingTitle, true}, {"body", f.Body, maxFindingBody, true}, {"suggestion", f.Suggestion, maxFindingAdvice, false}, {"path", f.Path, maxFindingPath, false}} {
			if field.required && strings.TrimSpace(field.text) == "" {
				return runs.Review{}, "", fmt.Errorf("finding %d: %s is required", n, field.name)
			}
			if len([]rune(field.text)) > field.max {
				return runs.Review{}, "", fmt.Errorf("finding %d: %s is longer than %d characters", n, field.name, field.max)
			}
		}
		side := f.Side
		switch {
		case f.Path == "" && (f.Line != 0 || side != ""):
			return runs.Review{}, "", fmt.Errorf("finding %d: a line needs its path", n)
		case f.Path != "" && f.Line <= 0:
			return runs.Review{}, "", fmt.Errorf("finding %d: a path needs a line of the diff, 1 or more", n)
		case side != "" && side != "LEFT" && side != "RIGHT":
			return runs.Review{}, "", fmt.Errorf("finding %d: side must be LEFT or RIGHT", n)
		case f.Path != "" && side == "":
			side = "RIGHT"
		}
		r.Findings = append(r.Findings, runs.ReviewFinding{ID: "f" + strconv.Itoa(n), Severity: f.Severity, Title: f.Title, Body: f.Body, Suggestion: f.Suggestion, Path: f.Path, Line: f.Line, Side: side})
	}
	canonical, _ := json.Marshal(r)
	sum := sha256.Sum256(canonical)
	return r, hex.EncodeToString(sum[:]), nil
}

// reviewReport is a submitted review as the presentation renders and posts
// it, pinned to head.
func submittedReport(r runs.Review, head string) presentation.ReviewReport {
	report := presentation.ReviewReport{Format: presentation.ReviewFormatV2, Submitted: true, Title: "Review", Verdict: r.Verdict, Summary: r.Summary, Findings: []presentation.ReviewFinding{}}
	if r.Number > 0 {
		report.Title = "Review of pull request #" + strconv.Itoa(r.Number)
	}
	for _, f := range r.Findings {
		finding := presentation.ReviewFinding{ID: f.ID, Severity: f.Severity, Title: f.Title, Why: f.Body, Suggestion: f.Suggestion}
		if f.Path != "" {
			finding.Location = &presentation.ReviewLocation{Path: f.Path, Line: f.Line, Side: f.Side}
		}
		report.Findings = append(report.Findings, finding)
	}
	report.Pin(head)
	return report
}

// submitReviewTool is submit_review for one turn.
func (p *Platform) submitReviewTool(req runtime.Request) sdktypes.Tool {
	return &sdktypes.ToolFunc{
		Def: submitReviewDef,
		Fn: func(ctx context.Context, args map[string]any) (string, error) {
			if req.RunID == "" {
				return "", errors.New("submit_review: only a run may submit a review")
			}
			run, err := p.Runs.Get(req.Tenant, req.RunID)
			if err != nil {
				return "", errors.New("submit_review: this run is not recorded")
			}
			var to reviewSubmitter
			if _, kind, _, ok := channelRepository(run.Tag().Channel); ok && kind == "pull" {
				if st := p.surfaces["github"].seat(run.Tenant, run.Client); st != nil {
					to, _ = st.peer.(reviewSubmitter)
				}
				if to == nil {
					return "", errors.New("submit_review: the GitHub installation this pull request came through is not connected, so the review cannot be posted")
				}
			}
			out, err := p.submitReview(ctx, to, run, args)
			if err != nil {
				return "", fmt.Errorf("submit_review: %w", err)
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		},
	}
}

// submitReviewWait bounds how long a call waits for another call of the
// same run that is posting its review, and submitReviewPoll is how often it
// looks.
const (
	submitReviewWait = 90 * time.Second
	submitReviewPoll = 50 * time.Millisecond
)

// submitReview is the executor. Every call claims the run's one review on
// its record (runs.Index.ClaimReview, a versioned write) before anything is
// posted, whatever its arguments: of calls made at once one posts, and the
// others wait for its outcome. When it posted, a call with the same
// arguments returns its result and one with others is refused; when it
// failed, the next call claims and posts its own. The claimer posts through to (nil for a run with
// no pull request, whose review is recorded only), and completes the record
// with the event actually posted, GitHub's id and its address. A post that
// is refused or fails releases the claim, so a corrected or repeated call
// may post.
func (p *Platform) submitReview(ctx context.Context, to reviewSubmitter, run runs.Run, args map[string]any) (submitReviewResult, error) {
	review, digest, err := readSubmitReview(args)
	if err != nil {
		return submitReviewResult{}, err
	}
	review.Digest, review.At = digest, p.now()
	if review.At.IsZero() {
		review.At = time.Now().UTC()
	}
	tag := run.Tag()
	repo, kind, number, onGitHub := channelRepository(tag.Channel)
	onPull := onGitHub && kind == "pull"
	if onPull {
		if runShape(run) != wire.ShapeReview {
			return submitReviewResult{}, errors.New("this run was not asked for a review; call start_review first when the person asked for one, or answer in prose")
		}
		review.Head, review.Repo, review.Number = p.reviewedHead(run), repo, number
		if !transport.ValidSHA(review.Head) {
			return submitReviewResult{}, errors.New("the reviewed commit is not pinned, so the review cannot be posted")
		}
	}
	token := claimToken()
	deadline := time.Now().Add(submitReviewWait)
	for {
		held, claimed, err := p.Runs.ClaimReview(run.Tenant, run.ID, token, time.Now(), review)
		if err != nil {
			return submitReviewResult{}, errors.New("the review could not be recorded; try again")
		}
		if claimed {
			break
		}
		if held.Posted() {
			if held.Digest != digest {
				return submitReviewResult{}, fmt.Errorf("this run already submitted its review (%s); a run submits one review", cmpOr(held.URL, "recorded"))
			}
			return submittedResult(held), nil
		}
		// Another call is posting: wait for its outcome. If it posts, this
		// call returns or is refused above; if it fails, its claim is
		// released and this call claims next.
		if time.Now().After(deadline) {
			return submitReviewResult{}, errors.New("another call is still posting this run's review; try again")
		}
		select {
		case <-ctx.Done():
			return submitReviewResult{}, ctx.Err()
		case <-time.After(submitReviewPoll):
		}
	}
	release := func() {
		if err := p.Runs.ReleaseReview(run.Tenant, run.ID, token); err != nil {
			p.log.Warn("platform: a review claim could not be released", "run", run.ID, "error", err)
		}
	}
	if !onPull || to == nil {
		if err := p.Runs.RecordReview(run.Tenant, run.ID, token, "COMMENT", 0, ""); err != nil {
			release()
			return submitReviewResult{}, errors.New("the review could not be recorded; try again")
		}
		return submitReviewResult{Event: "COMMENT"}, nil
	}
	channel := tag.Channel
	if a, err := address.Parse(channel); err == nil {
		channel = a.WithParam("head_sha", review.Head).String()
	}
	view := transport.View{Tenant: run.Tenant, RunID: run.ID, Agent: run.Agent, Channel: channel}
	report := submittedReport(review, review.Head)
	// A review submitted at the wrap-up step, the last step before the
	// step limit, read only part of the change. The host says so, never
	// the model: the review opens by saying it stopped, never approves,
	// and an approve it cannot keep posts as a comment (github.SubmitReview).
	report.StoppedAtStepLimit = native.AtWrapUpStep(ctx)
	posted, err := to.SubmitReview(ctx, view, report)
	if err != nil {
		release()
		var refused *github.ApproveRefused
		switch {
		case errors.As(err, &refused):
			return submitReviewResult{}, fmt.Errorf("approve refused: %s. Nothing was posted", refused.Reason)
		case errors.Is(err, github.ErrHeadMoved):
			return submitReviewResult{}, errors.New("the pull request's head changed since this review started, so nothing was posted; review the new head")
		}
		return submitReviewResult{}, fmt.Errorf("the review was not posted (%v); nothing is recorded, so submit it again", err)
	}
	if err := p.Runs.RecordReview(run.Tenant, run.ID, token, posted.Event, posted.ID, posted.URL); err != nil {
		return submitReviewResult{}, errors.New("the review posted, and could not be recorded; call again with the same arguments")
	}
	review.Event, review.ID, review.URL = posted.Event, posted.ID, posted.URL
	out := submittedResult(review)
	if report.StoppedAtStepLimit && review.Verdict == "approve" && review.Event != "APPROVE" {
		out.Note = "Posted as " + strings.ToLower(strings.ReplaceAll(review.Event, "_", " ")) + ", not an approval: a review submitted at the step limit read only part of the change, so it never approves."
	}
	out.DroppedComments = posted.Dropped
	return out, nil
}

// claimToken names one call's claim on a run's review.
func claimToken() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// submittedResult is what a call answers with for a posted review. A
// verdict posted as another event says so, so the agent does not claim an
// approval GitHub does not show.
func submittedResult(r runs.Review) submitReviewResult {
	out := submitReviewResult{ReviewURL: r.URL, ID: r.ID, Event: r.Event}
	if r.Verdict == "approve" && r.Event != "" && r.Event != "APPROVE" {
		out.Note = "Posted as " + strings.ToLower(strings.ReplaceAll(r.Event, "_", " ")) + ", not an approval: this agent's review policy, the repository's settings or the commit's checks do not allow one."
	}
	return out
}

// reviewedTurn is reviewOutcome for the run a turn answers for. A call
// another run made, and a turn with no run, is not checked. A review run
// whose answer was forced at its step limit without a submitted review (it
// answered in text at its wrap-up step, or its tools were withheld at the
// limit) fails, and Humagen posts a short comment on the pull request
// saying the review stopped, written by the host and never read from the
// answer. forced comes from the turn's result, which the Humagen SDK's
// sandbox carries from humagen-sdk#288 on.
func (p *Platform) reviewedTurn(ctx context.Context, req runtime.Request, forced bool) error {
	if req.RunID == "" {
		return nil
	}
	run, err := p.Runs.Get(req.Tenant, req.RunID)
	if err != nil || run.Parent != "" {
		return nil
	}
	err = reviewOutcome(run)
	if err != nil && forced {
		p.postStepLimitNotice(ctx, run)
		return errors.New("a review was asked for and the agent reached its step limit before it submitted one with submit_review")
	}
	return err
}

// stepLimitSummary is the host's note on a review that stopped at its step
// limit before it was submitted.
const stepLimitSummary = "Humagen stopped this review at the agent's step limit, before the agent submitted it. Ask for the review again."

// postStepLimitNotice posts the host's comment on a review run's pull
// request that the review stopped at its step limit. It posts through the
// client's connector, once per run and head; a failure is logged.
func (p *Platform) postStepLimitNotice(ctx context.Context, run runs.Run) {
	if _, kind, _, ok := channelRepository(run.Tag().Channel); !ok || kind != "pull" {
		return
	}
	st := p.surfaces["github"].seat(run.Tenant, run.Client)
	if st == nil {
		return
	}
	to, ok := st.peer.(reviewSubmitter)
	head := p.reviewedHead(run)
	if !ok || !transport.ValidSHA(head) {
		return
	}
	p.postStepLimitNoticeTo(ctx, to, run, head)
}

// postStepLimitNoticeTo is postStepLimitNotice through to.
func (p *Platform) postStepLimitNoticeTo(ctx context.Context, to reviewSubmitter, run runs.Run, head string) {
	channel := run.Tag().Channel
	if a, err := address.Parse(channel); err == nil {
		channel = a.WithParam("head_sha", head).String()
	}
	report := submittedReport(runs.Review{Verdict: "comment", Summary: stepLimitSummary}, head)
	report.StoppedAtStepLimit = true
	if _, err := to.SubmitReview(ctx, transport.View{Tenant: run.Tenant, RunID: run.ID, Agent: run.Agent, Channel: channel}, report); err != nil {
		p.log.Warn("platform: the step-limit notice of a review could not be posted", "run", run.ID, "error", err)
	}
}

// reviewOutcome checks the end of a run asked for a review: it must have
// submitted one with submit_review, exactly once. A run that answered
// without it fails, with the reason; its answer is never read as a review.
func reviewOutcome(run runs.Run) error {
	if runShape(run) != wire.ShapeReview {
		return nil
	}
	if run.Review == nil || !run.Review.Posted() {
		return errors.New("a review was asked for and the agent did not submit one with submit_review")
	}
	return nil
}
