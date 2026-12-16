package github

import (
	"strings"
	"testing"

	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
)

func TestFailedReplyKeepsDiagnosticsOutOfGitHub(t *testing.T) {
	const link = "https://console.example/go/session/opaque"
	for reason, want := range map[string]string{
		"HTTP 429":                      "too many requests",
		"deadline exceeded":             "timed out",
		"status 403":                    "lacks permission",
		"data guard: deadline exceeded": "held back",
		"provider anthropic: data guard: request withheld by policy: chat request exceeds 65536 bytes (it was 81234 bytes)":                                                                                                                                                                                               "64 KiB limit",
		"provider anthropic: data guard: request withheld by policy: chat request has 1302 separate text fields, more than the 1024 the guard reads at once":                                                                                                                                                              "separate parts",
		"provider anthropic: data guard: request withheld by policy: chat request has 1302 separate text fields, more than the 1024 the guard reads at once; the agent's instructions and tool definitions alone take 1210 of them, too many for a project the guard inspects with its model: give the agent fewer tools": "fewer tools",
		"provider anthropic: data guard: request withheld by policy: the guard's policy refused the request to api.anthropic.com":                                                                                                                                                                                         "guard policy",
		"provider anthropic: data guard: request withheld by policy: the guard could not read the request to api.anthropic.com":                                                                                                                                                                                           "could not read",
		"provider anthropic: data guard: request withheld by policy: the run has no project for the guard to check its request against":                                                                                                                                                                                   "only within a project",
		"provider anthropic: data guard: request withheld by policy: the run's project changed while the guard was deciding":                                                                                                                                                                                              "project changed",
		"provider anthropic: data guard: no verified decision: the guard did not answer within 1m30s":                                                                                                                                                                                                                     "in time",
		"provider anthropic: data guard: no verified decision: the guard could not be reached":                                                                                                                                                                                                                            "could not check",
		"unknown": "could not finish",
	} {
		v := transport.View{Status: "failed", Agent: "@private", Text: "private draft", Error: reason + "\n@private https://private.example/?token=private"}
		got := RenderComment(v, link)
		if !strings.Contains(got, want) || !strings.Contains(got, link) || strings.Contains(got, "private") {
			t.Errorf("failure %q: %q", reason, got)
		}
	}
}
