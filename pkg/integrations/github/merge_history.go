package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
)

const (
	publicEventPages     = 3
	publicEventPageSize  = 100
	publicMergeReadLimit = 18
)

var (
	historyLogin = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	historyRepo  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}/[a-zA-Z0-9_.-]{1,100}$`)
)

// PublicMerge contains the details of one confirmed public merge.
type PublicMerge struct {
	Repository string
	Number     int
	Title      string
	At         time.Time
}

// PublicMergeHistory reports results from GitHub's bounded public activity feed.
type PublicMergeHistory struct {
	Merges  []PublicMerge
	Partial bool
}

type publicActivity struct {
	Type    string
	Public  bool
	At      time.Time `json:"created_at"`
	Actor   struct{ ID int64 }
	Repo    struct{ Name string }
	Payload struct {
		Action string
		Number int
	}
}

type publicPull struct {
	Number   int
	Title    string
	Merged   bool
	At       time.Time `json:"merged_at"`
	MergedBy struct {
		ID    int64
		Login string
	} `json:"merged_by"`
	Base struct {
		Repo struct {
			Name    string `json:"full_name"`
			Private *bool
		}
	}
}

// RecentPublicMerges looks up the current login by stable ID. A public
// close event is only a candidate until the pull request confirms its merger.
func RecentPublicMerges(ctx context.Context, client *http.Client, id int64, since time.Time, limit int) (PublicMergeHistory, error) {
	var history PublicMergeHistory
	if id <= 0 || limit < 1 || limit > 10 {
		return history, fmt.Errorf("github: invalid merge history request")
	}
	if client == nil {
		client = http.DefaultClient
	}
	publicClient := *client
	publicClient.Jar = nil
	publicClient.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrReadRedirected }
	var user struct {
		ID    int64
		Login string
		Type  string
	}
	status, _, err := readPublicHistory(ctx, &publicClient, fmt.Sprintf("/user/%d", id), &user)
	if err != nil {
		return history, err
	}
	if status != http.StatusOK || user.ID != id || user.Type != "User" || !historyLogin.MatchString(user.Login) {
		return history, fmt.Errorf("github: could not verify the linked GitHub user")
	}

	seen := make(map[Ref]bool)

scan:
	for page := 1; page <= publicEventPages; page++ {
		var activity []publicActivity
		path := fmt.Sprintf("/users/%s/events/public?per_page=%d&page=%d", user.Login, publicEventPageSize, page)
		status, next, err := readPublicHistory(ctx, &publicClient, path, &activity)
		if err != nil || status != http.StatusOK {
			if len(history.Merges) == 0 {
				return history, publicHistoryError(status, err)
			}
			history.Partial = true
			break
		}
		for _, event := range activity[:min(len(activity), publicEventPageSize)] {
			if !event.Public || event.Actor.ID != id || event.Type != "PullRequestEvent" || event.At.Before(since) ||
				(event.Payload.Action != "closed" && event.Payload.Action != "merged") {
				continue
			}
			owner, repo, _ := strings.Cut(event.Repo.Name, "/")
			if !historyRepo.MatchString(event.Repo.Name) || repo == "." || repo == ".." || event.Payload.Number <= 0 {
				continue
			}
			ref := Ref{Owner: strings.ToLower(owner), Repo: strings.ToLower(repo), Number: event.Payload.Number}
			if seen[ref] {
				continue
			}
			if len(seen) == publicMergeReadLimit {
				history.Partial = true
				break scan
			}
			seen[ref] = true
			var pull publicPull
			path := fmt.Sprintf("/repos/%s/pulls/%d", event.Repo.Name, ref.Number)
			status, _, err := readPublicHistory(ctx, &publicClient, path, &pull)
			if status == http.StatusNotFound || err == ErrReadRedirected {
				history.Partial = true
				continue
			}
			if err != nil || status != http.StatusOK {
				if len(history.Merges) == 0 {
					return history, publicHistoryError(status, err)
				}
				history.Partial = true
				break scan
			}
			if pull.Number == ref.Number && pull.Merged && pull.MergedBy.ID == id && !pull.At.IsZero() && !pull.At.Before(since) &&
				pull.Base.Repo.Private != nil && !*pull.Base.Repo.Private && strings.EqualFold(pull.Base.Repo.Name, event.Repo.Name) {
				title := []rune(strings.Join(strings.Fields(pull.Title), " "))
				history.Merges = append(history.Merges, PublicMerge{
					Repository: pull.Base.Repo.Name, Number: pull.Number,
					Title: string(title[:min(len(title), 240)]), At: pull.At,
				})
				if len(history.Merges) == limit {
					break scan
				}
			}
		}
		if !next {
			break
		}
		if page == publicEventPages || len(seen) == publicMergeReadLimit {
			history.Partial = true
			break
		}
	}
	slices.SortFunc(history.Merges, newestMerge)
	return history, nil
}

func newestMerge(a, b PublicMerge) int { return b.At.Compare(a.At) }

func publicHistoryError(status int, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("github: public activity lookup returned HTTP %d", status)
}

func readPublicHistory(ctx context.Context, client *http.Client, path string, out any) (int, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, transport.GitHubBaseURL+path, nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		if resp != nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return resp.StatusCode, false, ErrReadRedirected
		}
		if ctx.Err() != nil {
			return 0, false, ctx.Err()
		}
		return 0, false, fmt.Errorf("github: could not reach the public API")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out); err != nil {
			return resp.StatusCode, false, fmt.Errorf("github: could not read public activity")
		}
	}
	return resp.StatusCode, strings.Contains(resp.Header.Get("Link"), `rel="next"`), nil
}
