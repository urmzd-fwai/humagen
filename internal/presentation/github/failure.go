package github

import "regexp"

// GitHub comments and check summaries can reach everyone who reads the repo.
// Match known causes, but never interpolate a provider response, tool name,
// model ID, or any other part of a runtime error into a public message.
var failureReasons = []struct {
	match   *regexp.Regexp
	message string
}{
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
