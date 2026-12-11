package ghclient

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// account is the user GitHub names on a review, comment or commit. It is nil
// when the account is gone, or when no account has a commit's email.
type account struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// identity is the account's login and whether it is a bot's.
func (a *account) identity() (string, bool) {
	if a == nil {
		return "", false
	}
	return a.Login, a.Type == "Bot" || strings.HasSuffix(a.Login, "[bot]")
}

// pages reads every page of a REST list into target, a slice of pages.
func (c *Client) pages(ctx context.Context, repository, operation, endpoint string, target any) error {
	if err := validRepository(repository); err != nil {
		return err
	}
	output, err := c.run(ctx, repository, operation, nil, "api", "--method", "GET", "--paginate", "--slurp", endpoint+"?per_page=100")
	if err != nil {
		return err
	}
	return decode(operation, output, target)
}

// ReviewComment is one text written on a PR: a review's, a comment on a line
// of its diff, or a comment on the PR itself.
type ReviewComment struct {
	Login string
	Bot   bool
	Body  string
	URL   string
	Path  string
	At    time.Time
}

// ReviewComments lists the texts written on a PR, oldest first: submitted
// reviews with a body, comments on its diff and comments on the PR. Pending
// reviews, which only their author can see, are left out.
func (c *Client) ReviewComments(ctx context.Context, repository string, number int) ([]ReviewComment, error) {
	var reviews [][]struct {
		User        *account   `json:"user"`
		Body        string     `json:"body"`
		URL         string     `json:"html_url"`
		State       string     `json:"state"`
		SubmittedAt *time.Time `json:"submitted_at"`
	}
	if err := c.pages(ctx, repository, "list reviews", fmt.Sprintf("repos/%s/pulls/%d/reviews", repository, number), &reviews); err != nil {
		return nil, err
	}
	type comment struct {
		User      *account  `json:"user"`
		Body      string    `json:"body"`
		URL       string    `json:"html_url"`
		Path      string    `json:"path"`
		CreatedAt time.Time `json:"created_at"`
	}
	var onDiff, onPR [][]comment
	if err := c.pages(ctx, repository, "list review comments", fmt.Sprintf("repos/%s/pulls/%d/comments", repository, number), &onDiff); err != nil {
		return nil, err
	}
	if err := c.pages(ctx, repository, "list comments", fmt.Sprintf("repos/%s/issues/%d/comments", repository, number), &onPR); err != nil {
		return nil, err
	}
	found := []ReviewComment{}
	for _, page := range reviews {
		for _, review := range page {
			if review.State == "PENDING" || review.SubmittedAt == nil || strings.TrimSpace(review.Body) == "" {
				continue
			}
			login, bot := review.User.identity()
			found = append(found, ReviewComment{Login: login, Bot: bot, Body: review.Body, URL: review.URL, At: *review.SubmittedAt})
		}
	}
	for _, page := range slices.Concat(onDiff, onPR) {
		for _, each := range page {
			if strings.TrimSpace(each.Body) == "" {
				continue
			}
			login, bot := each.User.identity()
			found = append(found, ReviewComment{Login: login, Bot: bot, Body: each.Body, URL: each.URL, Path: each.Path, At: each.CreatedAt})
		}
	}
	slices.SortStableFunc(found, func(a, b ReviewComment) int { return a.At.Compare(b.At) })
	return found, nil
}

// Commit is one commit of a PR.
type Commit struct {
	SHA     string
	Login   string
	Bot     bool
	At      time.Time
	Message string
	URL     string
}

// PullCommits lists a PR's commits, oldest first. GitHub lists at most 250.
func (c *Client) PullCommits(ctx context.Context, repository string, number int) ([]Commit, error) {
	var pages [][]struct {
		SHA    string   `json:"sha"`
		URL    string   `json:"html_url"`
		Author *account `json:"author"`
		Commit struct {
			Message   string `json:"message"`
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := c.pages(ctx, repository, "list commits", fmt.Sprintf("repos/%s/pulls/%d/commits", repository, number), &pages); err != nil {
		return nil, err
	}
	commits := []Commit{}
	for _, page := range pages {
		for _, each := range page {
			login, bot := each.Author.identity()
			commits = append(commits, Commit{SHA: each.SHA, Login: login, Bot: bot, At: each.Commit.Committer.Date, Message: each.Commit.Message, URL: each.URL})
		}
	}
	return commits, nil
}
