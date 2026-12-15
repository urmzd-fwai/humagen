package platform

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type publicIssueTransport func(*http.Request) (*http.Response, error)

func (f publicIssueTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSharedSlackPublicIssue(t *testing.T) {
	const link = "<https://github.com/acme/site/pull/12|PR>"
	calls := 0
	status := http.StatusOK
	transport := publicIssueTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://api.github.com/repos/acme/site/issues/12" || len(r.Header) != 0 {
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"number":12,"title":"example","state":"open","body":"do not copy"}`))}, nil
	})
	allowed := func(o, r string) bool { return o == "acme" && r == "site" }
	for _, s := range []string{"https://github.com/acme/site/issues/12/extra", "https://github.com/acme/../pull/12", "https://github.com/acme/secret/pull/12", "https://github.com.example/acme/site/pull/12"} {
		if publicIssue(t.Context(), s, allowed, transport) != "" || calls != 0 {
			t.Fatal(s)
		}
	}
	got := publicIssue(t.Context(), link, allowed, transport)
	if calls != 1 || !strings.Contains(got, "example") || strings.Contains(got, "do not copy") {
		t.Fatal(got)
	}
	status = http.StatusFound
	if publicIssue(t.Context(), link, allowed, transport) != "" || calls != 2 {
		t.Fatal("redirect")
	}
}
