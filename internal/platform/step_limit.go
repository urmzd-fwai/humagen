package platform

import (
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"

	"github.com/urmzd/humagen/internal/wire"
)

// Step limits. A step is one model call of a turn that calls tools, so an
// agent that reads ten files and answers takes eleven. Each step sends the
// turn's whole context again, so the limit bounds a turn's cost as well as
// its time; a budget still bounds what a workspace spends across runs.
const (
	// DefaultMaxSteps is the limit of an agent that sets no max_steps.
	// The Humagen SDK's own default of 10 stopped reviewers that read their context,
	// the checks and five files before they could answer.
	DefaultMaxSteps = 16
	// ReviewerMaxSteps is the limit the reviewers ship with. A review reads
	// its context and checks (two steps) and one file per step, then
	// answers: the median pull request here changes 10 files and the
	// 75th percentile 21, so 32 covers most reviews with room for a
	// specialist or two.
	ReviewerMaxSteps = 32
	// AnalystMaxSteps is the limit the analyst ships with: a report reads
	// several summaries and failures before it answers.
	AnalystMaxSteps = 20
)

// stepLimitPrompt is what an agent at its step limit is told when it is
// asked for its answer with its tools withheld. The host also marks the
// answer, so a model that ignores the words still cannot pass it off as
// finished work.
const stepLimitPrompt = "You have reached the step limit for this request, so your tools are off. " +
	"Answer now from what you have already found. Say plainly that you stopped at your step limit " +
	"and that the work may be incomplete, and name what you did not get to. " +
	"Do not claim anything you did not check."

// hostPrompts are the messages the platform writes into a turn itself, as
// a user message the model reads. They are not the person's words, so the
// data guard's fitting never takes one for the person's newest message
// (fitWatch.Wrote). A new prompt of the host's belongs here.
var hostPrompts = []string{stepLimitPrompt}

// stepLimitOptions are the options every native turn runner is built with
// for its step limit: the platform's default, and a forced answer at the
// limit instead of a failure.
func stepLimitOptions() []native.Option {
	return []native.Option{native.WithMaxIter(DefaultMaxSteps), native.WithForceFinal(stepLimitPrompt)}
}

// failsAtStepLimit reports whether an agent's run fails at its step limit
// instead of answering. The approval agent's answer decides a tool call; a
// decision made without finishing its checks is not one, so the call waits
// for a person instead.
func failsAtStepLimit(s wire.AgentSpec) bool {
	return wire.NormalizeName(s.Name) == BuiltinApprover
}
