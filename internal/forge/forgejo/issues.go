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

const TrackerName = "forgejo"

const (
	maxIssuePages = 8
	// maxUpdatedIssuePages bounds the issues read since a time, which
	// Labelled must read to the end.
	maxUpdatedIssuePages = 100
	// maxTimelinePages bounds an issue's timeline. A longer one fails closed.
	maxTimelinePages = 20
	// maxReplyPages bounds the comments read from one repository in one
	// poll. More fail with tracker.ErrTooManyReplies.
	maxReplyPages = 40
)

// Forgejo's timeline shows a label by its current name, even for an event from
// before a rename, so names remembers each label's name. NewIssues sets the
// options' Name, Server, Assignee and Connect.
func NewIssues(server Options, names tracker.LabelNames, options labeltracker.Options) (*labeltracker.Tracker, error) {
	options.Name, options.Server, options.Assignee = TrackerName, server.Host, server.Handle
	options.Connect = "List the repository in the `issues.repositories` of the forge for " + server.Host + " in Jidoka's config, then hand the issue to Jidoka again."
	return labeltracker.New(issues{host: server.Host, client: newClient(server.APIURL, server.Token), names: names}, options)
}

// A label's key is its ID.
type issues struct {
	host   string
	client *client
	names  tracker.LabelNames
}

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

// A login can be renamed and then taken by someone else, so a user is known by
// their numeric ID.
func (u *user) id() string {
	if u == nil || u.ID <= 0 {
		return ""
	}
	return strconv.FormatInt(u.ID, 10)
}

// Forgejo has no apps that label or comment as themselves.
func (u *user) neutral() tracker.User { return tracker.User{ID: u.id()} }

func (found issue) id() string { return strconv.Itoa(found.Number) }

func (comment issueComment) id() string { return strconv.FormatInt(comment.ID, 10) }

func (event timelineEvent) labelOn() bool { return event.Type == "label" && event.Body == "1" }

// The body of a comment is not in the id, because someone can edit it.
func (event timelineEvent) id() string {
	var label int64
	if event.Label != nil {
		label = event.Label.ID
	}
	return fmt.Sprintf("%s %s %s %d %t", event.Type, event.CreatedAt, event.User.id(), label, event.labelOn())
}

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

// Forgejo lists the issues that were created last first, and only a newer
// Forgejo takes a sort. So a part of the list says nothing about the update
// times of the rest. With since set, Labelled reads the list to its end.
// With no since, it stops at maxIssuePages and says that there are more. With
// since, a list longer than maxUpdatedIssuePages fails.
func (h issues) Labelled(ctx context.Context, repo forge.RepoRef, name string, since time.Time) ([]labeltracker.Issue, bool, error) {
	query := url.Values{"state": {"open"}, "type": {"issues"}, "labels": {name}}
	limit := maxIssuePages
	if !since.IsZero() {
		query.Set("since", since.UTC().Format(time.RFC3339))
		limit = maxUpdatedIssuePages
	}
	found, err := checkedList(ctx, h.client, repoPath(repo)+"/issues", query, limit, issue.id, nil)
	more := errors.Is(err, errLongList)
	if more && !since.IsZero() {
		return nil, false, fmt.Errorf("forgejo: more than %d pages of issues on %s updated since %s: %w", maxUpdatedIssuePages, repo, since.Format(time.RFC3339), err)
	}
	if err != nil && !more {
		return nil, false, err
	}
	labelled := make([]labeltracker.Issue, len(found))
	for i, each := range found {
		labelled[i] = each.neutral()
	}
	return labelled, more, nil
}

// NamedAt also records the names repo's labels have now.
func (h issues) NamedAt(ctx context.Context, repo forge.RepoRef) (map[string]time.Time, error) {
	found, err := list[label](ctx, h.client, repoPath(repo)+"/labels", nil, maxListPages, nil)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(found))
	for _, each := range found {
		names[strconv.FormatInt(each.ID, 10)] = each.Name
	}
	return h.names.SeeLabels(ctx, TrackerName+":"+h.host, names, time.Now())
}

// TextChangedAt has no answer. Forgejo's API says when an issue was last
// updated, which a label or a comment changes too. It does not say when the
// issue's text was.
func (issues) TextChangedAt(context.Context, forge.RepoRef, int) (time.Time, error) {
	return time.Time{}, labeltracker.ErrNoTextHistory
}

// A label event's body is 1 when the label went on.
func (h issues) LabelEvents(ctx context.Context, repo forge.RepoRef, number int) ([]labeltracker.LabelEvent, error) {
	path := fmt.Sprintf("%s/issues/%d/timeline", repoPath(repo), number)
	timeline, err := checkedList(ctx, h.client, path, nil, maxTimelinePages, timelineEvent.id, nil)
	if errors.Is(err, errLongList) {
		return nil, labeltracker.ErrLongTimeline
	}
	if err != nil {
		return nil, err
	}
	var events []labeltracker.LabelEvent
	for _, event := range timeline {
		if event.Type == "label" && event.Label != nil {
			events = append(events, labeltracker.LabelEvent{Key: strconv.FormatInt(event.Label.ID, 10), On: event.labelOn(), By: event.User.neutral(), At: event.CreatedAt})
		}
	}
	return events, nil
}

// Forgejo lists the repository's comments oldest first, so the first past until
// ends the read.
func (h issues) Comments(ctx context.Context, repo forge.RepoRef, since, until time.Time) ([]labeltracker.Comment, error) {
	pastUntil := func(comment issueComment) bool { return !until.IsZero() && comment.CreatedAt.After(until) }
	query := url.Values{"since": {since.UTC().Format(time.RFC3339)}}
	found, err := checkedList(ctx, h.client, repoPath(repo)+"/issues/comments", query, maxReplyPages, issueComment.id, pastUntil)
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

// Forgejo's issues have no status, and it has no API for a board's columns.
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

// Forgejo's edit replaces the assignees, so Assign sends them all. Forgejo
// ignores assignees from an account that may not change them.
func (h issues) Assign(ctx context.Context, repo forge.RepoRef, number int, assignees []string, login string) ([]string, error) {
	answer, err := h.edit(ctx, repo, number, map[string]any{"assignees": append(slices.Clone(assignees), login)})
	return answer.Assignees, err
}

func (h issues) edit(ctx context.Context, repo forge.RepoRef, number int, change map[string]any) (labeltracker.Issue, error) {
	var answer issue
	err := h.client.do(ctx, http.MethodPatch, fmt.Sprintf("%s/issues/%d", repoPath(repo), number), nil, change, &answer)
	return answer.neutral(), err
}
