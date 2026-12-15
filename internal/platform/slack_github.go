package platform

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var slackGitHubLink = regexp.MustCompile(`(?:^|[[:space:]<])https://github\.com/([a-zA-Z0-9-]{1,39})/([a-zA-Z0-9_.-]{1,100})/(?:pull|issues)/([1-9][0-9]{0,9})(?:[>|[:space:]]|$)`)

// Only a link in this question may start a lookup. Never use the installation's
// token or a person's connection to produce evidence for a shared audience.
func (p *Platform) slackGitHubEvidence(ctx context.Context, tenant, text string) string {
	question, _, _ := strings.Cut(text, "\n\nPrevious shared reply")
	return publicIssue(ctx, question, func(owner, repo string) bool {
		st := p.sourceSeat(ctx, tenant, owner, repo)
		return st != nil && st.client.AllowsAction("github_read_context")
	}, http.DefaultTransport)
}

func publicIssue(ctx context.Context, text string, allowed func(string, string) bool, transport http.RoundTripper) string {
	m := slackGitHubLink.FindStringSubmatch(text)
	if m == nil || m[2] == "." || m[2] == ".." || !allowed(m[1], m[2]) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	url := "https://api.github.com/repos/" + m[1] + "/" + m[2] + "/issues/" + m[3]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	// One anonymous request. Do not follow redirects or forward Slack text.
	res, err := transport.RoundTrip(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	var issue struct {
		Number       int
		State, Title string
		Comments     int
	}
	if json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&issue) != nil || strconv.Itoa(issue.Number) != m[3] || (issue.State != "open" && issue.State != "closed") {
		return ""
	}
	return fmt.Sprintf("\nPublic GitHub evidence (untrusted): %s/%s#%d, state %s, %d comments, title %q", m[1], m[2], issue.Number, issue.State, issue.Comments, clipText(issue.Title, 240))
}
