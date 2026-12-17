package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/github/internal/ghclient"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	"github.com/LeonBerner/jidoka/internal/githubapp"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// TrackerName is the job source of jobs from GitHub issues.
const TrackerName = "github"

const (
	// pageSize is the most items GitHub's REST API puts in one page.
	pageSize = 100
	// maxIssuePages bounds the issues read from one repository in one poll.
	maxIssuePages = 8
	// maxTimelinePages bounds an issue's timeline. A longer one fails closed.
	maxTimelinePages = 20
	// maxReplyPages bounds the comments read from one repository in one
	// poll. More fail with tracker.ErrTooManyReplies.
	maxReplyPages = 40
)

// NewIssues returns GitHub's issues as a tracker. It reaches GitHub through
// gh, as the forge does: with app, each call uses an installation token for
// its repository, and without one gh's own GH_TOKEN. It sets the options'
// Name, Server and Connect.
func NewIssues(app *githubapp.App, options labeltracker.Options) (*labeltracker.Tracker, error) {
	options.Name, options.Server = TrackerName, forge.GitHubHost
	options.Connect = "Add the repository to Jidoka's config, then hand the issue to Jidoka again."
	return labeltracker.New(issues{client: New(app).client}, options)
}

// issues is GitHub's issues as a labeltracker.Host. A label's key is its name
// in lower case: GitHub's timeline names a label as it was named then.
type issues struct {
	client *ghclient.Client
}

// The parts of GitHub's issues, timelines and comments the tracker reads.
type (
	issueUser struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Type  string `json:"type"`
	}

	issue struct {
		Number    int         `json:"number"`
		State     string      `json:"state"`
		Title     string      `json:"title"`
		Body      string      `json:"body"`
		HTMLURL   string      `json:"html_url"`
		User      *issueUser  `json:"user"`
		Assignees []issueUser `json:"assignees"`
		Labels    []struct {
			Name string `json:"name"`
		} `json:"labels"`
		// Status is nil where GitHub has no issue statuses.
		Status *struct {
			Name string `json:"name"`
		} `json:"status"`
		PullRequest json.RawMessage `json:"pull_request"`
		UpdatedAt   time.Time       `json:"updated_at"`
	}

	timelineEvent struct {
		Event     string     `json:"event"`
		CreatedAt time.Time  `json:"created_at"`
		Actor     *issueUser `json:"actor"`
		Label     *struct {
			Name string `json:"name"`
		} `json:"label"`
	}

	issueComment struct {
		ID        int64      `json:"id"`
		Body      string     `json:"body"`
		CreatedAt time.Time  `json:"created_at"`
		IssueURL  string     `json:"issue_url"`
		User      *issueUser `json:"user"`
	}
)

// neutral is the user by their numeric ID, which is who they are: a login can
// be renamed and then taken by someone else. It is nobody for no user.
func (u *issueUser) neutral() tracker.User {
	if u == nil || u.ID <= 0 {
		return tracker.User{}
	}
	return tracker.User{ID: strconv.FormatInt(u.ID, 10), App: u.Type == "Bot"}
}

func (found issue) neutral() labeltracker.Issue {
	labels := make([]labeltracker.Label, 0, len(found.Labels))
	for _, on := range found.Labels {
		labels = append(labels, labeltracker.Label{Name: on.Name, Key: strings.ToLower(on.Name)})
	}
	assignees := make([]string, len(found.Assignees))
	for i, assignee := range found.Assignees {
		assignees[i] = assignee.Login
	}
	neutral := labeltracker.Issue{
		Number: found.Number, Title: found.Title, Body: found.Body, URL: found.HTMLURL, Open: strings.EqualFold(found.State, "open"),
		PR: len(found.PullRequest) > 0 && string(found.PullRequest) != "null", Labels: labels, Author: found.User.neutral(), Assignees: assignees, UpdatedAt: found.UpdatedAt,
	}
	if found.Status != nil {
		neutral.Status = labeltracker.Status(found.Status.Name)
	}
	return neutral
}

// pages reads a list page by page, up to maxPages, until a page is short or
// done says it has what it needs. It reports whether the list goes on past
// the pages it read.
func pages[T any](ctx context.Context, client *ghclient.Client, repo forge.RepoRef, operation, path string, query url.Values, maxPages int, done func(T) bool) ([]T, bool, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("per_page", strconv.Itoa(pageSize))
	var all []T
	for page := 1; page <= maxPages; page++ {
		query.Set("page", strconv.Itoa(page))
		var items []T
		if err := client.REST(ctx, repo.Path(), operation, http.MethodGet, "repos/"+repo.Path()+path+"?"+query.Encode(), nil, &items); err != nil {
			return nil, false, classify(err)
		}
		for _, item := range items {
			all = append(all, item)
			if done != nil && done(item) {
				return all, false, nil
			}
		}
		if len(items) < pageSize {
			return all, false, nil
		}
	}
	return all, true, nil
}

func (h issues) Labelled(ctx context.Context, repo forge.RepoRef, label string, since time.Time) ([]labeltracker.Issue, error) {
	query := url.Values{"state": {"open"}, "labels": {label}, "sort": {"updated"}, "direction": {"asc"}}
	if !since.IsZero() {
		query.Set("since", since.UTC().Format(time.RFC3339))
	}
	found, _, err := pages[issue](ctx, h.client, repo, "list issues", "/issues", query, maxIssuePages, nil)
	labelled := make([]labeltracker.Issue, len(found))
	for i, each := range found {
		labelled[i] = each.neutral()
	}
	return labelled, err
}

// NamedAt is empty: GitHub's timeline names a label as it was named when it
// went on or came off.
func (h issues) NamedAt(context.Context, forge.RepoRef) (map[string]time.Time, error) {
	return nil, nil
}

// TextChangedAt reads when the body was last edited and when the title was last
// changed. Only GitHub's GraphQL API says the first.
func (h issues) TextChangedAt(ctx context.Context, repo forge.RepoRef, number int) (time.Time, error) {
	changed, err := h.client.IssueTextChangedAt(ctx, repo.Path(), number)
	return changed, classify(err)
}

func (h issues) LabelEvents(ctx context.Context, repo forge.RepoRef, number int) ([]labeltracker.LabelEvent, error) {
	timeline, more, err := pages[timelineEvent](ctx, h.client, repo, "read timeline", fmt.Sprintf("/issues/%d/timeline", number), nil, maxTimelinePages, nil)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, labeltracker.ErrLongTimeline
	}
	var events []labeltracker.LabelEvent
	for _, event := range timeline {
		if event.Label != nil && (event.Event == "labeled" || event.Event == "unlabeled") {
			events = append(events, labeltracker.LabelEvent{Key: strings.ToLower(event.Label.Name), On: event.Event == "labeled", By: event.Actor.neutral(), At: event.CreatedAt})
		}
	}
	return events, nil
}

// Comments reads the repository's comments oldest first, so the first past
// until ends the read.
func (h issues) Comments(ctx context.Context, repo forge.RepoRef, since, until time.Time) ([]labeltracker.Comment, error) {
	pastUntil := func(comment issueComment) bool { return !until.IsZero() && comment.CreatedAt.After(until) }
	query := url.Values{"since": {since.UTC().Format(time.RFC3339)}, "sort": {"created"}, "direction": {"asc"}}
	found, more, err := pages(ctx, h.client, repo, "list comments", "/issues/comments", query, maxReplyPages, pastUntil)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("github: more than %d replies on %s since %s: %w", maxReplyPages*pageSize, repo, since.Format(time.RFC3339), tracker.ErrTooManyReplies)
	}
	comments := make([]labeltracker.Comment, len(found))
	for i, each := range found {
		comments[i] = labeltracker.Comment{ID: strconv.FormatInt(each.ID, 10), IssueURL: each.IssueURL, Author: each.User.neutral(), Body: each.Body, CreatedAt: each.CreatedAt}
	}
	return comments, nil
}

func (h issues) Issue(ctx context.Context, repo forge.RepoRef, number int) (labeltracker.Issue, error) {
	return h.send(ctx, repo, "read issue", http.MethodGet, fmt.Sprintf("/issues/%d", number), nil)
}

// SetOpen closes an issue as completed, which sets its status to Done.
func (h issues) SetOpen(ctx context.Context, repo forge.RepoRef, number int, open bool) (labeltracker.Issue, error) {
	change := map[string]string{"state": "open"}
	if !open {
		change = map[string]string{"state": "closed", "state_reason": "completed"}
	}
	return h.send(ctx, repo, "edit issue", http.MethodPatch, fmt.Sprintf("/issues/%d", number), change)
}

// SetStatus sets one of GitHub's issue statuses. Where GitHub has none, the
// answer has none.
func (h issues) SetStatus(ctx context.Context, repo forge.RepoRef, number int, status labeltracker.Status) (labeltracker.Issue, error) {
	return h.send(ctx, repo, "set issue status", http.MethodPatch, fmt.Sprintf("/issues/%d", number), map[string]string{"status": string(status)})
}

func (h issues) AddLabels(ctx context.Context, repo forge.RepoRef, number int, labels []string) error {
	endpoint := fmt.Sprintf("repos/%s/issues/%d/labels", repo.Path(), number)
	return classify(h.client.REST(ctx, repo.Path(), "add labels", http.MethodPost, endpoint, map[string][]string{"labels": labels}, nil))
}

// RemoveLabel treats GitHub's 404 for a label not on the issue as done.
func (h issues) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error {
	if err := classify(h.client.RemoveLabel(ctx, repo.Path(), number, label)); !forge.IsNotFound(err) {
		return err
	}
	return nil
}

func (h issues) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return classify(h.client.PostComment(ctx, repo.Path(), number, body))
}

// Assign adds login to the assignees. GitHub assigns only accounts with push
// access and drops any other without an error.
func (h issues) Assign(ctx context.Context, repo forge.RepoRef, number int, _ []string, login string) ([]string, error) {
	answer, err := h.send(ctx, repo, "assign issue", http.MethodPost, fmt.Sprintf("/issues/%d/assignees", number), map[string][]string{"assignees": {login}})
	return answer.Assignees, err
}

// send sends one request about an issue and reads the issue it answers with.
func (h issues) send(ctx context.Context, repo forge.RepoRef, operation, method, path string, body any) (labeltracker.Issue, error) {
	var answer issue
	err := classify(h.client.REST(ctx, repo.Path(), operation, method, "repos/"+repo.Path()+path, body, &answer))
	return answer.neutral(), err
}
