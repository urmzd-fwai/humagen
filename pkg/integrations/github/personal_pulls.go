package github

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// PersonalPulls contains verified matches in repositories the linked user can read.
type PersonalPulls struct {
	NextPage     int `json:"next_page,omitempty"`
	Open, Merged []PersonalPull
	Closed       []PersonalPull `json:",omitempty"`
	Partial      bool
}
type PersonalPull struct {
	MergedAt   *time.Time `json:"merged_at,omitempty"`
	Author     string     `json:"author,omitempty"`
	MergedBy   string     `json:"merged_by,omitempty"`
	Repository string
	Number     int
	Title      string
	Draft      bool
	Head       string
	Workflows  []WorkflowRun `json:",omitempty"`
}
type PersonalPullAPI interface {
	PersonalPulls(context.Context, Ref, int64, time.Time, bool, int) (PersonalPulls, bool, error)
}

// PullFilter selects results. It never selects the account used for permission checks.
type PullFilter struct {
	State, Author, MergedBy string
}

type PullListAPI interface {
	ListPullRequests(context.Context, Ref, int64, time.Time, bool, int, PullFilter) (PersonalPulls, bool, error)
}

var pullLogin = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,38}$`)

// Normalize applies the same defaults to omitted and null filters.
func (f PullFilter) Normalize() (PullFilter, error) {
	if f.State == "" {
		f.State = "open"
		if f.MergedBy != "" {
			f.State = "merged"
		}
	}
	if f.State != "open" && f.State != "merged" && f.State != "closed" {
		return f, fmt.Errorf("state must be open, merged or closed")
	}
	if f.MergedBy != "" && f.State != "merged" {
		return f, fmt.Errorf("merged_by requires merged PRs")
	}
	if f.Author == "" {
		f.Author = "@me"
		if f.MergedBy != "" {
			f.Author = "*"
		}
	}
	if f.Author != "*" && f.Author != "@me" && !pullLogin.MatchString(f.Author) {
		return f, fmt.Errorf("invalid author")
	}
	if f.MergedBy != "" && f.MergedBy != "@me" && !pullLogin.MatchString(f.MergedBy) {
		return f, fmt.Errorf("invalid merged_by")
	}
	return f, nil
}

func matchesPullUser(filter string, id int64, login string, caller int64) bool {
	switch filter {
	case "*", "":
		return true
	case "@me":
		return id == caller
	default:
		return strings.EqualFold(login, filter)
	}
}

func (a *HTTPAPI) ListPullRequests(ctx context.Context, ref Ref, id int64, since time.Time, workflows bool, pageNumber int, filter PullFilter) (PersonalPulls, bool, error) {
	f, err := filter.Normalize()
	if err != nil {
		return PersonalPulls{}, false, err
	}
	return a.listPulls(ctx, ref, id, since, workflows, pageNumber, []PullFilter{f})
}

func (a *HTTPAPI) PersonalPulls(ctx context.Context, ref Ref, id int64, since time.Time, workflows bool, pageNumber int) (PersonalPulls, bool, error) {
	return a.listPulls(ctx, ref, id, since, workflows, pageNumber, []PullFilter{{State: "open", Author: "@me"}, {State: "merged", Author: "*", MergedBy: "@me"}})
}

func (a *HTTPAPI) listPulls(ctx context.Context, ref Ref, id int64, since time.Time, workflows bool, pageNumber int, filters []PullFilter) (PersonalPulls, bool, error) {
	var result PersonalPulls
	repo := ref.Owner + "/" + ref.Repo
	if pageNumber < 1 || pageNumber > 200 || !historyRepo.MatchString(repo) || ref.Repo == "." || ref.Repo == ".." {
		return result, false, fmt.Errorf("invalid repository")
	}
	login, permission, err := a.linkedPermission(ctx, ref, id)
	switch permission {
	case "read", "triage", "write", "maintain", "admin":
	default:
		return result, false, err
	}
	for _, f := range filters {
		filter := "is:open"
		switch f.State {
		case "merged":
			filter = "is:merged merged:>=" + since.UTC().Format("2006-01-02")
		case "closed":
			filter = "is:closed is:unmerged"
		}
		if f.Author != "*" {
			author := f.Author
			if author == "@me" {
				author = login
			}
			filter += " author:" + author
		}
		var matches struct {
			Total   int  `json:"total_count"`
			Partial bool `json:"incomplete_results"`
			Items   []struct{ Number int }
		}
		path := fmt.Sprintf("/search/issues?sort=updated&order=desc&per_page=5&page=%d&q=", pageNumber) + url.QueryEscape("repo:"+repo+" is:pr "+filter)
		found, err := a.readLinkedWriter(ctx, path, &matches)
		if err != nil || !found {
			result.Partial = true
			continue
		}
		result.Partial = result.Partial || matches.Partial
		if matches.Total > 5*pageNumber {
			result.Partial = true
			if pageNumber < 200 {
				result.NextPage = pageNumber + 1
			}
		}
		for _, match := range matches.Items[:min(len(matches.Items), 5)] {
			if match.Number < 1 {
				continue
			}
			var pull struct {
				publicPull
				State string
				Draft bool
				User  struct {
					ID    int64
					Login string
				}
				Head struct{ SHA string }
			}
			found, err := a.readLinkedWriter(ctx, fmt.Sprintf("/repos/%s/pulls/%d", repo, match.Number), &pull)
			if err != nil || !found {
				result.Partial = true
				continue
			}
			if pull.Number != match.Number || !strings.EqualFold(pull.Base.Repo.Name, repo) {
				continue
			}
			title := []rune(strings.Join(strings.Fields(pull.Title), " "))
			row := PersonalPull{Repository: repo, Number: pull.Number, Title: string(title[:min(240, len(title))]), Draft: pull.Draft, Head: pull.Head.SHA}
			if !matchesPullUser(f.Author, pull.User.ID, pull.User.Login, id) {
				continue
			}
			row.Author = pull.User.Login
			switch f.State {
			case "merged":
				if pull.Merged && matchesPullUser(f.MergedBy, pull.MergedBy.ID, pull.MergedBy.Login, id) && !pull.At.Before(since) {
					row.MergedAt = &pull.At
					row.MergedBy = pull.MergedBy.Login
					result.Merged = append(result.Merged, row)
				}
				continue
			case "closed":
				if pull.State == "closed" && !pull.Merged && pull.At.IsZero() {
					result.Closed = append(result.Closed, row)
				}
				continue
			}
			if pull.State != "open" {
				continue
			}
			if workflows && len(row.Head) == 40 {
				ref.Number = pull.Number
				page, err := a.WorkflowRuns(ReadWhereNamed(ctx), ref, row.Head, 1)
				if err != nil || page.NextPage != 0 {
					result.Partial = true
				}
				if err == nil {
					for _, run := range page.Runs {
						if run.HeadSHA == row.Head && len(row.Workflows) < 10 {
							row.Workflows = append(row.Workflows, run)
						} else {
							result.Partial = true
						}
					}
				}
			}
			result.Open = append(result.Open, row)
		}
	}
	_, permissionAfter, err := a.linkedPermission(ctx, ref, id)
	if err != nil || permissionAfter != permission {
		return PersonalPulls{}, false, err
	}
	return result, true, nil
}
