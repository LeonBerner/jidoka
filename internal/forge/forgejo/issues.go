package forgejo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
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

	// commentMarker ends every comment Jidoka posts on an issue, so its own
	// comments never read as a person's reply, even when the bot's token
	// belongs to an allowed user.
	commentMarker = "<!-- jidoka -->"
	startComment  = "Jidoka started a job for this issue. It will comment here with the pull request, or with what it found if no change is needed."
	finishComment = "Jidoka's pull request was merged. Closing this issue."
)

// IssueOptions configure a Forgejo's issues as a place work comes from.
type IssueOptions struct {
	// Repositories are the host/owner/name repositories to watch.
	Repositories []string
	// Label is the trigger label: putting it on an issue hands the issue to
	// Jidoka.
	Label string
	// InProgressLabel, when set, is put on while a job runs.
	InProgressLabel string
	// Labels remembers each label's name, since Forgejo's timeline shows a
	// label by its current name, even for an event from before a rename.
	Labels tracker.LabelNames
	// Log hears of a claim Forgejo did not take.
	Log io.Writer
}

// Issues is one Forgejo's issues as a tracker. An issue is Jidoka's while it
// is open and carries the trigger label, and the person who put the label on
// is read from the issue's timeline.
type Issues struct {
	host string
	// handle is the bot's login, which Start assigns each issue to.
	handle  string
	options IssueOptions
	client  *client
	// cannotAssign logs once that Forgejo does not assign the bot.
	cannotAssign sync.Once
}

var _ tracker.Tracker = (*Issues)(nil)

// NewIssues returns the issues of the Forgejo server describes.
func NewIssues(server Options, options IssueOptions) *Issues {
	return &Issues{host: server.Host, handle: server.Handle, options: options, client: newClient(server.APIURL, server.Token)}
}

func (t *Issues) Name() string { return TrackerName }

// Scope is the host, so each Forgejo keeps its own cursors and jobs.
func (t *Issues) Scope() string { return t.host }

// Unrouted says to list the repository on its forge.
func (t *Issues) Unrouted(reason string) string {
	return "Jidoka cannot start a job for this issue: " + reason + ".\n\n" +
		"List the repository in the `issues.repositories` of the forge for " + t.host + " in Jidoka's config, then hand the issue to Jidoka again."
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

// Assignments lists the open issues carrying the trigger label and updated
// after since, oldest first, with the person who last put the label on.
func (t *Issues) Assignments(ctx context.Context, since time.Time) ([]tracker.Assignment, error) {
	var assignments []tracker.Assignment
	for _, name := range t.options.Repositories {
		repo, err := t.repo(name)
		if err != nil {
			return nil, err
		}
		namedAt, err := t.seeLabels(ctx, repo)
		if err != nil {
			return nil, err
		}
		query := url.Values{"since": {since.UTC().Format(time.RFC3339)}}
		issues, err := t.labelled(ctx, repo, query)
		if err != nil {
			return nil, err
		}
		for _, found := range issues {
			if !found.UpdatedAt.After(since) {
				continue
			}
			changes, err := t.labelChanges(ctx, repo, found.Number)
			if err != nil {
				return nil, err
			}
			reference := issueRef(repo, found.Number)
			link := found.URL
			if link == "" {
				link = issueURL(repo, found.Number)
			}
			var given labelChange
			labels := make([]tracker.Label, 0, len(found.Labels))
			for _, on := range found.Labels {
				change := changes[on.ID]
				// Who put the label on before it took its name did not put
				// on a label of that name.
				if change.at.Before(namedAt[strconv.FormatInt(on.ID, 10)]) {
					change.by = ""
				}
				labels = append(labels, tracker.Label{Name: on.Name, By: change.by})
				if strings.EqualFold(on.Name, t.options.Label) {
					given = change
				}
			}
			assignments = append(assignments, tracker.Assignment{
				Key:        TrackerName + ":" + reference,
				Issue:      reference,
				Identifier: reference,
				Title:      found.Title,
				Body:       found.Body,
				URL:        link,
				Repo:       repo.String(),
				Labels:     labels,
				Actor:      given.by,
				GivenAt:    given.at,
				UpdatedAt:  found.UpdatedAt,
			})
		}
	}
	slices.SortStableFunc(assignments, func(a, b tracker.Assignment) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	return assignments, nil
}

// labelled lists a repository's open issues that carry the trigger label.
func (t *Issues) labelled(ctx context.Context, repo forge.RepoRef, query url.Values) ([]issue, error) {
	query = cloneQuery(query)
	query.Set("state", "open")
	query.Set("type", "issues")
	query.Set("labels", t.options.Label)
	found, err := list[issue](ctx, t.client, repoPath(repo)+"/issues", query, maxIssuePages, nil)
	if err != nil && !errors.Is(err, errLongList) {
		return nil, err
	}
	return slices.DeleteFunc(found, func(candidate issue) bool {
		return candidate.PullRequest != nil || candidate.State != "open" || !hasLabel(candidate.Labels, t.options.Label)
	}), nil
}

// labelChange is the last time a label went on or came off an issue: by is
// the ID of who put it on, and empty when it came off or the account is gone.
type labelChange struct {
	by string
	at time.Time
}

// seeLabels records the names repo's labels have now and returns when each
// took its name, by label ID.
func (t *Issues) seeLabels(ctx context.Context, repo forge.RepoRef) (map[string]time.Time, error) {
	found, err := list[label](ctx, t.client, repoPath(repo)+"/labels", nil, 0, nil)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(found))
	for _, each := range found {
		names[strconv.FormatInt(each.ID, 10)] = each.Name
	}
	return t.options.Labels.SeeLabels(ctx, TrackerName+":"+t.host, names, time.Now())
}

// labelChanges reads the issue's timeline for the last change to each label,
// by label ID. It fails closed, with no changes, when the timeline is longer
// than Jidoka reads.
func (t *Issues) labelChanges(ctx context.Context, repo forge.RepoRef, number int) (map[int64]labelChange, error) {
	path := fmt.Sprintf("%s/issues/%d/timeline", repoPath(repo), number)
	events, err := list[timelineEvent](ctx, t.client, path, nil, maxTimelinePages, nil)
	if errors.Is(err, errLongList) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	changes := map[int64]labelChange{}
	for _, event := range events {
		if event.Type != "label" || event.Label == nil {
			continue
		}
		id := event.Label.ID
		if event.CreatedAt.Before(changes[id].at) {
			continue
		}
		change := labelChange{at: event.CreatedAt}
		if event.Body == "1" {
			change.by = event.User.id()
		}
		changes[id] = change
	}
	return changes, nil
}

// Start opens the issue, puts the trigger and in-progress labels on, assigns
// the bot and says Jidoka is on it.
func (t *Issues) Start(ctx context.Context, reference, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	opened, err := t.setState(ctx, repo, number, "open")
	if err != nil {
		return err
	}
	labels := []string{t.options.Label}
	if t.options.InProgressLabel != "" {
		labels = append(labels, t.options.InProgressLabel)
	}
	path := fmt.Sprintf("%s/issues/%d/labels", repoPath(repo), number)
	if err := t.client.do(ctx, http.MethodPost, path, nil, map[string][]string{"labels": labels}, nil); err != nil {
		return err
	}
	t.claim(ctx, repo, number, opened.Assignees)
	return t.Comment(ctx, reference, startComment, "")
}

// claim adds the bot to the issue's assignees, unless it is one already.
// Forgejo's edit replaces the assignees, so the ones the issue has are sent
// with it. Forgejo ignores assignees from an account that may not change
// them, so the answer is checked. A claim that does not land is logged, never
// an error: the trigger label is what makes the issue Jidoka's.
func (t *Issues) claim(ctx context.Context, repo forge.RepoRef, number int, assignees []user) {
	logins := make([]string, 0, len(assignees)+1)
	for _, assignee := range assignees {
		if strings.EqualFold(assignee.Login, t.handle) {
			return
		}
		logins = append(logins, assignee.Login)
	}
	if t.handle == "" {
		return
	}
	var answer issue
	path := fmt.Sprintf("%s/issues/%d", repoPath(repo), number)
	if err := t.client.do(ctx, http.MethodPatch, path, nil, map[string][]string{"assignees": append(logins, t.handle)}, &answer); err != nil {
		fmt.Fprintf(t.log(), "jidoka: forgejo: assign %s on %s#%d: %v\n", t.handle, repo, number, err)
		return
	}
	if !slices.ContainsFunc(answer.Assignees, func(assignee user) bool { return strings.EqualFold(assignee.Login, t.handle) }) {
		t.cannotAssign.Do(func() {
			fmt.Fprintf(t.log(), "jidoka: forgejo: %s cannot assign %s on %s#%d, so issues do not show they are Jidoka's; give the account write access to the repository\n", t.host, t.handle, repo, number)
		})
	}
}

func (t *Issues) log() io.Writer {
	if t.options.Log == nil {
		return io.Discard
	}
	return t.options.Log
}

// Replies lists the comments people left on open issues carrying the trigger
// label, created after since and, unless until is zero, no later than until,
// oldest first. Jidoka's own comments carry its marker and are left out.
func (t *Issues) Replies(ctx context.Context, since, until time.Time) ([]tracker.Reply, error) {
	var replies []tracker.Reply
	for _, name := range t.options.Repositories {
		repo, err := t.repo(name)
		if err != nil {
			return nil, err
		}
		issues, err := t.labelled(ctx, repo, nil)
		if err != nil {
			return nil, err
		}
		if len(issues) == 0 {
			continue
		}
		assigned := map[int]bool{}
		for _, found := range issues {
			assigned[found.Number] = true
		}
		// Forgejo lists a repository's comments oldest first, so the first
		// past until ends the read.
		pastUntil := func(comment issueComment) bool { return !until.IsZero() && comment.CreatedAt.After(until) }
		query := url.Values{"since": {since.UTC().Format(time.RFC3339)}}
		comments, err := list(ctx, t.client, repoPath(repo)+"/issues/comments", query, maxReplyPages, pastUntil)
		if errors.Is(err, errLongList) {
			return nil, fmt.Errorf("forgejo: more than %d pages of replies on %s since %s: %w", maxReplyPages, repo, since.Format(time.RFC3339), tracker.ErrTooManyReplies)
		}
		if err != nil {
			return nil, err
		}
		for _, comment := range comments {
			if pastUntil(comment) || !comment.CreatedAt.After(since) {
				continue
			}
			if comment.User.id() == "" || strings.TrimSpace(comment.Body) == "" || strings.Contains(comment.Body, commentMarker) {
				continue
			}
			number, ok := issueNumber(comment.IssueURL)
			if !ok || !assigned[number] {
				continue
			}
			reference := issueRef(repo, number)
			replies = append(replies, tracker.Reply{
				Key: TrackerName + ":" + reference,
				// Comment IDs are only unique on one Forgejo.
				ID:        t.host + "/" + strconv.FormatInt(comment.ID, 10),
				Issue:     reference,
				Author:    comment.User.id(),
				Body:      comment.Body,
				CreatedAt: comment.CreatedAt,
			})
		}
	}
	slices.SortStableFunc(replies, func(a, b tracker.Reply) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return replies, nil
}

// Comment posts body on the issue with Jidoka's marker.
func (t *Issues) Comment(ctx context.Context, reference, body, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	if !strings.Contains(body, commentMarker) {
		body = strings.TrimRight(body, "\n") + "\n\n" + commentMarker
	}
	return t.client.comment(ctx, repo, number, body)
}

// Review comments that Jidoka opened a pull request for the issue. Forgejo
// has no API for a board's columns, so the issue stays as it is.
func (t *Issues) Review(ctx context.Context, reference, comment, key string) error {
	return t.Comment(ctx, reference, comment, key)
}

// Return takes the in-progress label off and comments, because the job
// ended with no pull request.
func (t *Issues) Return(ctx context.Context, reference, comment, _ string) error {
	if err := t.stopProgress(ctx, reference); err != nil {
		return err
	}
	return t.Comment(ctx, reference, comment, "")
}

// Fail takes the in-progress label off and says why the job failed. The
// trigger label stays, so a reply runs the job again.
func (t *Issues) Fail(ctx context.Context, reference, reason, _ string) error {
	if err := t.stopProgress(ctx, reference); err != nil {
		return err
	}
	return t.Comment(ctx, reference, "Jidoka's job failed: "+reason+"\n\nReply here to tell it what to change, and it will run again.", "")
}

// Finish takes Jidoka's labels off, closes the issue and says why.
func (t *Issues) Finish(ctx context.Context, reference, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	if err := t.client.removeLabel(ctx, repo, number, t.options.Label); err != nil {
		return err
	}
	if err := t.stopProgress(ctx, reference); err != nil {
		return err
	}
	if _, err := t.setState(ctx, repo, number, "closed"); err != nil {
		return err
	}
	return t.Comment(ctx, reference, finishComment, "")
}

// States reads whether each issue still carries the trigger label and is
// still open. An issue Forgejo no longer has is left out.
func (t *Issues) States(ctx context.Context, references []string) (map[string]tracker.IssueState, error) {
	states := make(map[string]tracker.IssueState, len(references))
	for _, reference := range references {
		repo, number, err := t.parse(reference)
		if err != nil {
			return nil, err
		}
		found, err := t.client.issue(ctx, repo, number)
		if forge.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		states[reference] = tracker.IssueState{Assigned: hasLabel(found.Labels, t.options.Label), Active: found.State == "open"}
	}
	return states, nil
}

func (t *Issues) stopProgress(ctx context.Context, reference string) error {
	if t.options.InProgressLabel == "" {
		return nil
	}
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	return t.client.removeLabel(ctx, repo, number, t.options.InProgressLabel)
}

// setState opens or closes the issue, and returns it as it is then.
func (t *Issues) setState(ctx context.Context, repo forge.RepoRef, number int, state string) (issue, error) {
	var answer issue
	err := t.client.do(ctx, http.MethodPatch, fmt.Sprintf("%s/issues/%d", repoPath(repo), number), nil, map[string]string{"state": state}, &answer)
	return answer, err
}

// repo parses a watched repository, which must be on this Forgejo.
func (t *Issues) repo(name string) (forge.RepoRef, error) {
	repo, err := forge.ParseRepo(name)
	if err != nil {
		return forge.RepoRef{}, fmt.Errorf("forgejo: %w", err)
	}
	if repo.Host != t.host {
		return forge.RepoRef{}, fmt.Errorf("forgejo: %s is not on %s", name, t.host)
	}
	return repo, nil
}

// parse reads an issue reference, host/owner/name#number.
func (t *Issues) parse(reference string) (forge.RepoRef, int, error) {
	name, text, ok := strings.Cut(reference, "#")
	number, err := strconv.Atoi(text)
	if !ok || err != nil || number <= 0 {
		return forge.RepoRef{}, 0, fmt.Errorf("forgejo: %q is not an issue", reference)
	}
	repo, err := t.repo(name)
	return repo, number, err
}

func issueRef(repo forge.RepoRef, number int) string {
	return repo.String() + "#" + strconv.Itoa(number)
}

// issueNumber reads the number from an issue's web link, which ends in
// /issues/<number>.
func issueNumber(link string) (int, bool) {
	parsed, err := url.Parse(link)
	if err != nil {
		return 0, false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 2 || parts[len(parts)-2] != "issues" {
		return 0, false
	}
	number, err := strconv.Atoi(parts[len(parts)-1])
	return number, err == nil && number > 0
}

func hasLabel(labels []label, name string) bool {
	return slices.ContainsFunc(labels, func(on label) bool { return strings.EqualFold(on.Name, name) })
}
