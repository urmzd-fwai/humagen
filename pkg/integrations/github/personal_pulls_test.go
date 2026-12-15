package github

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPersonalPullsVerifiesPrivateRepositoryUserAndMerger(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		checks := 0
		head := strings.Repeat("a", 40)
		client := &http.Client{Transport: appRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := ""
			switch r.URL.Path {
			case "/user/42":
				body = `{"id":42,"login":"ana"}`
			case "/repos/acme/site/collaborators/ana/permission":
				checks++
				body = `{"user":{"id":42},"permission":"read"}`
				if revoked && checks == 2 {
					body = `{"user":{"id":54},"permission":"read"}`
				}
			case "/search/issues":
				if !strings.Contains(r.URL.Query().Get("q"), "repo:acme/site ") {
					t.Fatal(r.URL)
				}
				if strings.Contains(r.URL.Query().Get("q"), "is:open author:ana") {
					body = `{"total_count":1,"items":[{"number":1}]}`
				} else {
					body = `{"total_count":7,"items":[{"number":2},{"number":3}]}`
				}
			case "/repos/acme/site/pulls/1":
				body = fmt.Sprintf(`{"number":1,"title":"open","state":"open","user":{"id":42},"head":{"sha":"%s"},"base":{"repo":{"full_name":"acme/site","private":true}}}`, head)
			case "/repos/acme/site/actions/runs":
				if r.URL.Query().Get("head_sha") != head {
					t.Fatalf("queried wrong CI head: %s", r.URL)
				}
				body = fmt.Sprintf(`{"workflow_runs":[{"id":15,"name":"test","status":"completed","conclusion":"failure","head_sha":"%s"}]}`, head)
			case "/repos/acme/site/pulls/2", "/repos/acme/site/pulls/3":
				n := 2
				id := 42
				if strings.HasSuffix(r.URL.Path, "/3") {
					n = 3
					id = 99
				}
				body = fmt.Sprintf(`{"number":%d,"title":"merged","merged":true,"merged_at":"2026-11-30T00:00:00Z","merged_by":{"id":%d},"base":{"repo":{"full_name":"acme/site","private":true}}}`, n, id)
			default:
				t.Fatal(r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		result, allowed, err := NewHTTPAPI("fixture", client).PersonalPulls(t.Context(), Ref{Owner: "acme", Repo: "site"}, 42, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), true, 1)
		if err != nil || allowed == revoked {
			t.Fatalf("allowed %v error %v", allowed, err)
		}
		if revoked {
			if len(result.Open)+len(result.Merged) != 0 {
				t.Fatal("returned revoked data")
			}
			continue
		}
		if len(result.Open) != 1 || result.Open[0].Number != 1 || len(result.Open[0].Workflows) != 1 || result.Open[0].Workflows[0].Conclusion != "failure" || len(result.Merged) != 1 || result.Merged[0].Number != 2 || !result.Partial || result.NextPage != 2 {
			t.Fatal(result)
		}
	}
}

func TestPullFiltersKeepTheReaderSeparate(t *testing.T) {
	for _, tc := range []struct {
		filter PullFilter
		query  string
		want   int
	}{
		{PullFilter{}, "is:open author:ana", 0},
		{PullFilter{Author: "ben"}, "is:open author:ben", 1},
		{PullFilter{Author: "*"}, "is:open", 1},
		{PullFilter{State: "closed", Author: "ben"}, "is:closed is:unmerged author:ben", 1},
		{PullFilter{State: "merged"}, "is:merged merged:>=2026-11-01 author:ana", 0},
		{PullFilter{MergedBy: "@me"}, "is:merged merged:>=2026-11-01", 1},
		{PullFilter{MergedBy: "ben"}, "is:merged merged:>=2026-11-01", 0},
		{PullFilter{Author: "ANa", MergedBy: "@me"}, "is:merged merged:>=2026-11-01 author:ANa", 0},
	} {
		t.Run(tc.query+tc.filter.MergedBy, func(t *testing.T) {
			searches, checks := 0, 0
			client := &http.Client{Transport: appRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				body := ""
				switch r.URL.Path {
				case "/user/42":
					body = `{"id":42,"login":"ana"}`
				case "/repos/acme/site/collaborators/ana/permission":
					checks++
					body = `{"user":{"id":42},"permission":"read"}`
				case "/search/issues":
					searches++
					if r.URL.Query().Get("q") != "repo:acme/site is:pr "+tc.query {
						t.Fatal(r.URL)
					}
					body = `{"total_count":1,"items":[{"number":1}]}`
				case "/repos/acme/site/pulls/1":
					state := "open"
					merged := strings.HasPrefix(tc.query, "is:merged")
					if !strings.HasPrefix(tc.query, "is:open") {
						state = "closed"
					}
					at := "null"
					if merged {
						at = `"2026-11-30T00:00:00Z"`
					}
					body = fmt.Sprintf(`{"number":1,"state":%q,"merged":%t,"merged_at":%s,"merged_by":{"id":42,"login":"ana"},"user":{"id":43,"login":"ben"},"head":{"sha":"%s"},"base":{"repo":{"full_name":"acme/site"}}}`, state, merged, at, strings.Repeat("a", 40))
				default:
					t.Fatal(r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			result, ok, err := NewHTTPAPI("fixture", client).ListPullRequests(t.Context(), Ref{Owner: "acme", Repo: "site"}, 42, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), false, 1, tc.filter)
			if err != nil || !ok || searches != 1 || checks != 2 || len(result.Open)+len(result.Merged)+len(result.Closed) != tc.want {
				t.Fatalf("%+v %v checks=%d searches=%d", result, err, checks, searches)
			}
		})
	}
	for _, filter := range []PullFilter{{State: "other"}, {Author: "ana repo:elsewhere/private"}, {State: "open", MergedBy: "@me"}, {MergedBy: "*"}} {
		if _, err := filter.Normalize(); err == nil {
			t.Fatal(filter)
		}
	}
}
