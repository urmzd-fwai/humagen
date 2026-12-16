package github

import "regexp"

// GitHub comments and check summaries can reach everyone who reads the repo.
// Match known causes, but never interpolate a provider response, tool name,
// model ID, or any other part of a runtime error into a public message.
var failureReasons = []struct {
	match   *regexp.Regexp
	message string
}{
	// The data guard's reason, in fixed words (internal/dataguard/refusal.go).
	{regexp.MustCompile(`(?is)\bdata guard:.*(chat request exceeds \d+ bytes|larger than it inspects)`), "The conversation grew past the data guard's 64 KiB limit. Start a new conversation, or ask for less at once."},
	{regexp.MustCompile(`(?is)\bdata guard:.*instructions and tool definitions alone take \d+ of them`), "The agent's instructions and tools leave the conversation too little room under the data guard's limit in this project. Ask an admin to give it fewer tools."},
	{regexp.MustCompile(`(?is)\bdata guard:.*separate text fields, more than the \d+ the guard reads`), "The request had more separate parts than the data guard reads at once. Start a new conversation, or ask for less at once."},
	{regexp.MustCompile(`(?is)\bdata guard:.*the guard's policy refused`), "The data guard's policy kept the request from the model. An admin can check the project's guard policy."},
	{regexp.MustCompile(`(?is)\bdata guard:.*the guard could not read the request`), "The data guard could not read the request, so it held it back."},
	{regexp.MustCompile(`(?is)\bdata guard:.*project changed while the guard`), "The conversation's project changed while the data guard was checking the request. Try again."},
	{regexp.MustCompile(`(?is)\bdata guard:.*no project for the guard`), "The data guard checks a request only within a project, and this conversation has none."},
	{regexp.MustCompile(`(?is)\bdata guard:.*the guard did not answer`), "The data guard did not finish checking the request in time. Try again."},
	{regexp.MustCompile(`(?is)\bdata guard:.*no verified decision`), "The data guard could not check the request. Try again shortly."},
	{regexp.MustCompile(`(?i)\bdata guard:`), "The data guard held back the request."},
	{regexp.MustCompile(`(?i)needs a model provider`), "Ask an admin to enable a model provider."},
	{regexp.MustCompile(`(?i)budget|spend limit|insufficient (credit|fund)|(status|http)[: ]+402\b`), "The spending limit was reached."},
	{regexp.MustCompile(`(?i)credential|api[_ -]?key|unauthorized|(status|http)[: ]+401\b`), "Ask an admin to check the connection credentials."},
	{regexp.MustCompile(`(?i)permission denied|access denied|denied by (policy|grant)|forbidden|(status|http)[: ]+403\b`), "The agent lacks permission for this action."},
	{regexp.MustCompile(`(?i)rate.?limit|too many requests|(status|http)[: ]+429\b`), "A service received too many requests. Try again later."},
	{regexp.MustCompile(`(?i)timed? ?out|deadline exceeded`), "The request timed out. Try again."},
	{regexp.MustCompile(`(?i)not connected|needs (a|the person's own) connection`), "Check your connections before trying again."},
	{regexp.MustCompile(`(?i)unavailable|connection refused|(status|http)[: ]+50[234]\b`), "A service is unavailable. Try again later."},
	{regexp.MustCompile(`(?i)max(imum)? iterations|response truncated \(finish reason`), "Try dividing the request into smaller steps."},
	{regexp.MustCompile(`(?i)checkout failed|could not check out`), "The agent could not check out the repository."},
}

func renderFailure(reason string) string {
	const prefix = "**Humagen could not finish.**"
	for _, cause := range failureReasons {
		if cause.match.MatchString(reason) {
			return prefix + " " + cause.message
		}
	}
	return prefix
}
