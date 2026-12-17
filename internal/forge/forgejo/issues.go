package forgejo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// TrackerName is the job source of jobs from Forgejo issues, on any
// Forgejo.
const TrackerName = "forgejo"

const (
	// maxIssuePages bounds the issues read from one repository in one poll.
	maxIssuePages = 8
	// maxTimelinePages bounds an issue's timeline. A longer one fails closed.
	maxTimelinePages = 20
	// maxReplyPages bounds the comments read from one repository in one
	// poll. More fail with tracker.ErrTooManyReplies.
	maxReplyPages = 40
)

// NewIssues returns the issues of the Forgejo server describes as a tracker,
// which assigns each issue it starts to the server's handle. names remembers
// each label's name, since Forgejo's timeline shows a label by its current
// name, even for an event from before a rename. It sets the options' Name,
// Server, Assignee and Connect.
func NewIssues(server Options, names tracker.LabelNames, options labeltracker.Options) (*labeltracker.Tracker, error) {
	options.Name, options.Server, options.Assignee = TrackerName, server.Host, server.Handle
	options.Connect = "List the repository in the `issues.repositories` of the forge for " + server.Host + " in Jidoka's config, then hand the issue to Jidoka again."
	return labeltracker.New(issues{host: server.Host, client: newClient(server.APIURL, server.Token), names: names}, options)
}

// issues is one Forgejo's issues as a labeltracker.Host. A label's key is
// its ID.
type issues struct {
	host   string
	client *client
	names  tracker.LabelNames
}

// The parts of Forgejo's timeline and comments the tracker reads.
type (
	timelineEvent struct {
		Type      string    `json:"type"`
		Body      string    `json:"body"`
		User      *user     `json:"user"`
		Label     *label    `json:"label"`
		CreatedAt time.Time `json:"created_at"`
	}

	issueComment struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		User      *user     `json:"user"`
		IssueURL  string    `json:"issue_url"`
		CreatedAt time.Time `json:"created_at"`
	}
)

// id is the user's numeric ID, which is who they are: a login can be renamed
// and then taken by someone else. It is empty for no user.
func (u *user) id() string {
	if u == nil || u.ID <= 0 {
		return ""
	}
	return strconv.FormatInt(u.ID, 10)
}

// neutral is the user by that ID, and nobody for no user. Forgejo has no apps
// that label or comment as themselves.
func (u *user) neutral() tracker.User { return tracker.User{ID: u.id()} }

func (found issue) neutral() labeltracker.Issue {
	labels := make([]labeltracker.Label, len(found.Labels))
	for i, on := range found.Labels {
		labels[i] = labeltracker.Label{Name: on.Name, Key: strconv.FormatInt(on.ID, 10)}
	}
	assignees := make([]string, len(found.Assignees))
	for i, assignee := range found.Assignees {
		assignees[i] = assignee.Login
	}
	return labeltracker.Issue{
		Number: found.Number, Title: found.Title, Body: found.Body, URL: found.URL, Open: found.State == "open",
		PR: found.PullRequest != nil, Labels: labels, Author: found.User.neutral(), Assignees: assignees, UpdatedAt: found.UpdatedAt,
	}
}

func (h issues) Labelled(ctx context.Context, repo forge.RepoRef, name string, since time.Time) ([]labeltracker.Issue, error) {
	query := url.Values{"state": {"open"}, "type": {"issues"}, "labels": {name}}
	if !since.IsZero() {
		query.Set("since", since.UTC().Format(time.RFC3339))
	}
	found, err := list[issue](ctx, h.client, repoPath(repo)+"/issues", query, maxIssuePages, nil)
	if err != nil && !errors.Is(err, errLongList) {
		return nil, err
	}
	labelled := make([]labeltracker.Issue, len(found))
	for i, each := range found {
		labelled[i] = each.neutral()
	}
	return labelled, nil
}

// NamedAt records the names repo's labels have now and returns when each
// took its name, by label ID.
func (h issues) NamedAt(ctx context.Context, repo forge.RepoRef) (map[string]time.Time, error) {
	found, err := list[label](ctx, h.client, repoPath(repo)+"/labels", nil, 0, nil)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(found))
	for _, each := range found {
		names[strconv.FormatInt(each.ID, 10)] = each.Name
	}
	return h.names.SeeLabels(ctx, TrackerName+":"+h.host, names, time.Now())
}

// TextChangedAt has no answer: Forgejo's API says when an issue was last
// updated, which a label or a comment changes too, and not when its text was.
func (issues) TextChangedAt(context.Context, forge.RepoRef, int) (time.Time, error) {
	return time.Time{}, labeltracker.ErrNoTextHistory
}

// LabelEvents reads the issue's timeline. A label event's body is 1 when the
// label went on.
func (h issues) LabelEvents(ctx context.Context, repo forge.RepoRef, number int) ([]labeltracker.LabelEvent, error) {
	path := fmt.Sprintf("%s/issues/%d/timeline", repoPath(repo), number)
	timeline, err := list[timelineEvent](ctx, h.client, path, nil, maxTimelinePages, nil)
	if errors.Is(err, errLongList) {
		return nil, labeltracker.ErrLongTimeline
	}
	if err != nil {
		return nil, err
	}
	var events []labeltracker.LabelEvent
	for _, event := range timeline {
		if event.Type == "label" && event.Label != nil {
			events = append(events, labeltracker.LabelEvent{Key: strconv.FormatInt(event.Label.ID, 10), On: event.Body == "1", By: event.User.neutral(), At: event.CreatedAt})
		}
	}
	return events, nil
}

// Comments reads the repository's comments, which Forgejo lists oldest
// first, so the first past until ends the read.
func (h issues) Comments(ctx context.Context, repo forge.RepoRef, since, until time.Time) ([]labeltracker.Comment, error) {
	pastUntil := func(comment issueComment) bool { return !until.IsZero() && comment.CreatedAt.After(until) }
	query := url.Values{"since": {since.UTC().Format(time.RFC3339)}}
	found, err := list(ctx, h.client, repoPath(repo)+"/issues/comments", query, maxReplyPages, pastUntil)
	if errors.Is(err, errLongList) {
		return nil, fmt.Errorf("forgejo: more than %d pages of replies on %s since %s: %w", maxReplyPages, repo, since.Format(time.RFC3339), tracker.ErrTooManyReplies)
	}
	if err != nil {
		return nil, err
	}
	comments := make([]labeltracker.Comment, len(found))
	for i, each := range found {
		comments[i] = labeltracker.Comment{ID: strconv.FormatInt(each.ID, 10), IssueURL: each.IssueURL, Author: each.User.neutral(), Body: each.Body, CreatedAt: each.CreatedAt}
	}
	return comments, nil
}

func (h issues) Issue(ctx context.Context, repo forge.RepoRef, number int) (labeltracker.Issue, error) {
	found, err := h.client.issue(ctx, repo, number)
	return found.neutral(), err
}

func (h issues) SetOpen(ctx context.Context, repo forge.RepoRef, number int, open bool) (labeltracker.Issue, error) {
	state := "closed"
	if open {
		state = "open"
	}
	return h.edit(ctx, repo, number, map[string]any{"state": state})
}

// SetStatus does nothing: Forgejo's issues have no status, and it has no API
// for a board's columns.
func (h issues) SetStatus(context.Context, forge.RepoRef, int, labeltracker.Status) (labeltracker.Issue, error) {
	return labeltracker.Issue{}, nil
}

func (h issues) AddLabels(ctx context.Context, repo forge.RepoRef, number int, labels []string) error {
	return h.client.do(ctx, http.MethodPost, fmt.Sprintf("%s/issues/%d/labels", repoPath(repo), number), nil, map[string][]string{"labels": labels}, nil)
}

func (h issues) RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, name string) error {
	return h.client.removeLabel(ctx, repo, number, name)
}

func (h issues) Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return h.client.comment(ctx, repo, number, body)
}

// Assign sends the assignees with login, since Forgejo's edit replaces them.
// Forgejo ignores assignees from an account that may not change them.
func (h issues) Assign(ctx context.Context, repo forge.RepoRef, number int, assignees []string, login string) ([]string, error) {
	answer, err := h.edit(ctx, repo, number, map[string]any{"assignees": append(slices.Clone(assignees), login)})
	return answer.Assignees, err
}

// edit changes the issue and returns it as it is then.
func (h issues) edit(ctx context.Context, repo forge.RepoRef, number int, change map[string]any) (labeltracker.Issue, error) {
	var answer issue
	err := h.client.do(ctx, http.MethodPatch, fmt.Sprintf("%s/issues/%d", repoPath(repo), number), nil, change, &answer)
	return answer.neutral(), err
}
