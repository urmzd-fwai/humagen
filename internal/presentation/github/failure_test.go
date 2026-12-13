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
		"unknown":                       "could not finish",
	} {
		v := transport.View{Status: "failed", Agent: "@private", Text: "private draft", Error: reason + "\n@private https://private.example/?token=private"}
		got := RenderComment(v, link)
		if !strings.Contains(got, want) || !strings.Contains(got, link) || strings.Contains(got, "private") {
			t.Errorf("failure %q: %q", reason, got)
		}
	}
}
