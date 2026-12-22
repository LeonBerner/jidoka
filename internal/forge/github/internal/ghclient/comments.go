package ghclient

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

type account struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

func (a *account) neutral() forge.Account {
	if a == nil {
		return forge.Account{}
	}
	found := forge.Account{Login: a.Login, Bot: a.Type == "Bot" || strings.HasSuffix(a.Login, "[bot]")}
	if a.ID > 0 {
		found.ID = strconv.FormatInt(a.ID, 10)
	}
	return found
}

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

// checkedPages also finds a list that moved between two pages, as
// forge.ReadPages does. gh reads each page only once with --paginate.
func checkedPages[T any](ctx context.Context, c *Client, repository, operation, endpoint string, id func(T) int64) ([]T, error) {
	if err := validRepository(repository); err != nil {
		return nil, err
	}
	all, _, err := forge.ReadPages(forge.Pages[T]{
		Read: func(page int) ([]T, bool, error) {
			output, err := c.run(ctx, repository, operation, nil, "api", "--method", "GET", "--include", fmt.Sprintf("%s?per_page=100&page=%d", endpoint, page))
			if err != nil {
				return nil, false, err
			}
			header, body, err := splitIncluded(operation, output)
			if err != nil {
				return nil, false, err
			}
			var items []T
			err = decode(operation, body, &items)
			return items, !strings.Contains(header.Get("Link"), `rel="next"`), err
		},
		ID: func(item T) string { return strconv.FormatInt(id(item), 10) },
	})
	return all, err
}

// GitHub says DISMISSED in place of what a dismissed review said.
func reviewState(state string) forge.ReviewState {
	switch state {
	case "APPROVED":
		return forge.ReviewApproved
	case "CHANGES_REQUESTED":
		return forge.ReviewChangesRequested
	default:
		return forge.ReviewCommented
	}
}

func (c *Client) ReviewComments(ctx context.Context, repository string, number int) ([]forge.ReviewComment, error) {
	type review struct {
		ID          int64      `json:"id"`
		User        *account   `json:"user"`
		Body        string     `json:"body"`
		URL         string     `json:"html_url"`
		State       string     `json:"state"`
		SubmittedAt *time.Time `json:"submitted_at"`
	}
	type comment struct {
		ID        int64     `json:"id"`
		User      *account  `json:"user"`
		Body      string    `json:"body"`
		URL       string    `json:"html_url"`
		Path      string    `json:"path"`
		Line      int       `json:"line"`
		ReviewID  int64     `json:"pull_request_review_id"`
		CreatedAt time.Time `json:"created_at"`
	}
	// The reviews are read after the comments on the diff, so the review of
	// each comment read is among them.
	commentID := func(each comment) int64 { return each.ID }
	onDiff, err := checkedPages(ctx, c, repository, "list review comments", fmt.Sprintf("repos/%s/pulls/%d/comments", repository, number), commentID)
	if err != nil {
		return nil, err
	}
	reviews, err := checkedPages(ctx, c, repository, "list reviews", fmt.Sprintf("repos/%s/pulls/%d/reviews", repository, number), func(each review) int64 { return each.ID })
	if err != nil {
		return nil, err
	}
	onPR, err := checkedPages(ctx, c, repository, "list comments", fmt.Sprintf("repos/%s/issues/%d/comments", repository, number), commentID)
	if err != nil {
		return nil, err
	}
	found := []forge.ReviewComment{}
	add := func(text forge.ReviewComment) {
		if strings.TrimSpace(text.Body) != "" {
			found = append(found, text)
		}
	}
	submitted := map[int64]review{}
	for _, each := range reviews {
		if each.State == "PENDING" || each.SubmittedAt == nil {
			continue
		}
		submitted[each.ID] = each
		add(forge.ReviewComment{
			ID: forge.CommentID(forge.CommentReview, each.ID), Account: each.User.neutral(), Kind: forge.CommentReview, Review: reviewState(each.State),
			Body: each.Body, URL: each.URL, At: *each.SubmittedAt, PostedAt: *each.SubmittedAt,
		})
	}
	for _, each := range onDiff {
		posted, state := each.CreatedAt, forge.ReviewCommented
		if review, ok := submitted[each.ReviewID]; ok {
			state = reviewState(review.State)
			if review.SubmittedAt.After(posted) {
				posted = *review.SubmittedAt
			}
		}
		add(forge.ReviewComment{
			ID: forge.CommentID(forge.CommentDiff, each.ID), Account: each.User.neutral(), Kind: forge.CommentDiff, Review: state,
			Path: each.Path, Line: each.Line, Body: each.Body, URL: each.URL, At: each.CreatedAt, PostedAt: posted,
		})
	}
	for _, each := range onPR {
		add(forge.ReviewComment{
			ID: forge.CommentID(forge.CommentConversation, each.ID), Account: each.User.neutral(), Kind: forge.CommentConversation,
			Body: each.Body, URL: each.URL, At: each.CreatedAt, PostedAt: each.CreatedAt,
		})
	}
	slices.SortStableFunc(found, func(a, b forge.ReviewComment) int { return a.At.Compare(b.At) })
	return found, nil
}

type Commit struct {
	SHA     string
	Login   string
	Bot     bool
	At      time.Time
	Message string
	URL     string
}

// GitHub lists at most 250.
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
			author := each.Author.neutral()
			commits = append(commits, Commit{SHA: each.SHA, Login: author.Login, Bot: author.Bot, At: each.Commit.Committer.Date, Message: each.Commit.Message, URL: each.URL})
		}
	}
	return commits, nil
}
