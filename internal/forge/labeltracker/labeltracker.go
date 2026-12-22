// Package labeltracker is the tracker of a code host whose issues a person
// hands to Jidoka with a label, as on GitHub and Forgejo.
package labeltracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

const (
	startComment  = "Jidoka started a job for this issue. It will comment here with the pull request, or with what it found if no change is needed."
	finishComment = "Jidoka's pull request was merged. Closing this issue."
)

var ErrLongTimeline = errors.New("the timeline is longer than Jidoka reads")

var ErrNoTextHistory = errors.New("the host does not say when an issue's text changed")

type Status string

const (
	Todo       Status = "Todo"
	InProgress Status = "In progress"
	InReview   Status = "In review"
	Done       Status = "Done"
)

// An issue the host does not have fails with an error that forge.IsNotFound
// reads.
type Host interface {
	// Labelled lists the repository's issues that carry label and were
	// updated after since, or all of them when since is zero. It may list
	// pull requests and closed issues too, and issues updated at since: the
	// tracker leaves them out. When the list is longer than the host reads,
	// more is true. With since set, the list then holds the issues that were
	// updated first. With no since, it can hold any of them.
	Labelled(ctx context.Context, repo forge.RepoRef, label string, since time.Time) (issues []Issue, more bool, err error)
	// NamedAt returns when each of the repository's labels took the name it
	// has now, by Label.Key. It is for a host whose label events show a label
	// by that name even from before a rename, as Forgejo's do. A host whose
	// events keep the name a label had then returns none.
	NamedAt(ctx context.Context, repo forge.RepoRef) (map[string]time.Time, error)
	// TextChangedAt returns zero when the text did not change since the issue was
	// opened. It returns ErrNoTextHistory on a host that does not keep it.
	TextChangedAt(ctx context.Context, repo forge.RepoRef, number int) (time.Time, error)
	// LabelEvents lists the labels put on and taken off an issue, oldest
	// first. It fails with ErrLongTimeline when there are more than it reads.
	LabelEvents(ctx context.Context, repo forge.RepoRef, number int) ([]LabelEvent, error)
	// Comments lists the comments on the repository's issues created after
	// since, oldest first. With until set, it may stop at the first one
	// created after until. It fails with tracker.ErrTooManyReplies when there
	// are more than it reads.
	Comments(ctx context.Context, repo forge.RepoRef, since, until time.Time) ([]Comment, error)
	Issue(ctx context.Context, repo forge.RepoRef, number int) (Issue, error)
	// SetOpen opens an issue, or closes it as completed, and returns it as it
	// is then.
	SetOpen(ctx context.Context, repo forge.RepoRef, number int, open bool) (Issue, error)
	// SetStatus returns the issue as it is then. A host whose issues have no
	// status does nothing and returns none.
	SetStatus(ctx context.Context, repo forge.RepoRef, number int, status Status) (Issue, error)
	AddLabels(ctx context.Context, repo forge.RepoRef, number int, labels []string) error
	// A label not on the issue is no error.
	RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error
	Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error
	// Assign adds login to an issue's assignees, which are assignees now, and
	// returns the assignees the host kept. A host may drop an account it
	// cannot assign without an error.
	Assign(ctx context.Context, repo forge.RepoRef, number int, assignees []string, login string) ([]string, error)
}

type Issue struct {
	Number int
	Title  string
	Body   string
	URL    string
	Open   bool
	PR     bool
	Labels []Label
	Author tracker.User
	// Assignees are logins.
	Assignees []string
	Status    Status
	UpdatedAt time.Time
}

type Label struct {
	Name string
	// Key is how the host's label events name the label. It is the label's ID,
	// or its name in lower case on a host whose events carry no ID.
	Key string
}

type LabelEvent struct {
	Key string
	On  bool
	By  tracker.User
	At  time.Time
}

type Comment struct {
	ID string
	// IssueURL ends in /issues/<number>.
	IssueURL  string
	Author    tracker.User
	Body      string
	CreatedAt time.Time
}

// The adapter that owns the host sets Name, Server and Connect.
type Options struct {
	Name            string
	Server          string
	Connect         string
	Repositories    []string
	Label           string
	InProgressLabel string
	Assignee        string
	Log             io.Writer
}

type Tracker struct {
	host                          Host
	options                       Options
	repos                         []forge.RepoRef
	cannotAssign, cannotSetStatus sync.Once
}

var _ tracker.Tracker = (*Tracker)(nil)

func New(host Host, options Options) (*Tracker, error) {
	t := &Tracker{host: host, options: options}
	for _, name := range options.Repositories {
		repo, err := t.repo(name)
		if err != nil {
			return nil, err
		}
		t.repos = append(t.repos, repo)
	}
	return t, nil
}

func (t *Tracker) Name() string { return t.options.Name }

// Scope is empty on github.com, whose references name no host.
func (t *Tracker) Scope() string {
	if t.options.Server == forge.GitHubHost {
		return ""
	}
	return t.options.Server
}

func (t *Tracker) Unrouted(reason string) string {
	return "Jidoka cannot start a job for this issue: " + reason + ".\n\n" + t.options.Connect
}

// Who put a label on is nobody whenever it is not certain.
//
// A repository can have more issues than its host reads at once. Assignments
// then returns no issue from the time of the first issue left out, in any
// repository, so the poller's cursor stays before that issue.
func (t *Tracker) Assignments(ctx context.Context, since time.Time) ([]tracker.Assignment, error) {
	updated := make([][]Issue, len(t.repos))
	var horizon time.Time
	for i, repo := range t.repos {
		issues, cut, err := t.updated(ctx, repo, since)
		if err != nil {
			return nil, err
		}
		updated[i] = issues
		if !cut.IsZero() && (horizon.IsZero() || cut.Before(horizon)) {
			horizon = cut
		}
	}
	var assignments []tracker.Assignment
	for i, repo := range t.repos {
		namedAt, err := t.host.NamedAt(ctx, repo)
		if err != nil {
			return nil, err
		}
		for _, issue := range updated[i] {
			if !horizon.IsZero() && !issue.UpdatedAt.Before(horizon) {
				continue
			}
			changes, err := t.labelChanges(ctx, repo, issue.Number)
			if err != nil {
				return nil, err
			}
			var given labelChange
			labels := make([]tracker.Label, 0, len(issue.Labels))
			for _, on := range issue.Labels {
				change := changes[on.Key]
				// Who put the label on before it took its name did not put
				// on a label of that name.
				if change.at.Before(namedAt[on.Key]) {
					change.by = tracker.User{}
				}
				labels = append(labels, tracker.Label{Name: on.Name, By: change.by})
				if strings.EqualFold(on.Name, t.options.Label) {
					given = change
				}
			}
			reference := issueRef(repo, issue.Number)
			link := issue.URL
			if link == "" {
				link = "https://" + repo.Host + "/" + repo.Path() + "/issues/" + strconv.Itoa(issue.Number)
			}
			text, err := t.textSince(ctx, repo, issue, given)
			if err != nil {
				return nil, err
			}
			assignments = append(assignments, tracker.Assignment{
				Key:        t.options.Name + ":" + reference,
				Issue:      reference,
				Identifier: reference,
				Title:      issue.Title,
				Body:       issue.Body,
				URL:        link,
				Repo:       repo.String(),
				Labels:     labels,
				Actor:      given.by,
				Author:     issue.Author,
				GivenAt:    given.at,
				UpdatedAt:  issue.UpdatedAt,
				Text:       text,
			})
		}
	}
	slices.SortStableFunc(assignments, func(a, b tracker.Assignment) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	return assignments, nil
}

func (t *Tracker) textSince(ctx context.Context, repo forge.RepoRef, issue Issue, given labelChange) (tracker.Text, error) {
	if given.by.ID == "" {
		// Nobody known handed it over, so it starts nothing.
		return tracker.TextUnknown, nil
	}
	changed, err := t.host.TextChangedAt(ctx, repo, issue.Number)
	switch {
	case errors.Is(err, ErrNoTextHistory):
		return tracker.TextUnknown, nil
	case err != nil:
		return tracker.TextUnknown, err
	case changed.IsZero():
		return tracker.TextSame, nil
	// Times are whole seconds, so a change in the second the label went on may
	// be later than the label. One newer than the issue as it was read means
	// the text in hand is an older one.
	case !changed.Before(given.at) || changed.After(issue.UpdatedAt):
		return tracker.TextChanged, nil
	}
	return tracker.TextSame, nil
}

// updated returns the repository's issues that are Jidoka's and were updated
// after since. When the host has more than it read, cut is the update time of
// the first issue left out. Every issue returned is then older than cut.
//
// A read can be cut and still hold no issue to return, because the host also
// lists pull requests. The cursor of the poller cannot move without an issue, so
// updated reads on from cut.
func (t *Tracker) updated(ctx context.Context, repo forge.RepoRef, since time.Time) (issues []Issue, cut time.Time, err error) {
	for from := since; ; {
		found, more, err := t.host.Labelled(ctx, repo, t.options.Label, from)
		if err != nil {
			return nil, time.Time{}, err
		}
		cut = time.Time{}
		if more {
			slices.SortStableFunc(found, func(a, b Issue) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
			if found, cut, err = tracker.Oldest(found, func(issue Issue) time.Time { return issue.UpdatedAt }); err != nil {
				return nil, time.Time{}, fmt.Errorf("%s: %s: %w", t.options.Name, repo, err)
			}
		}
		issues = slices.DeleteFunc(found, func(issue Issue) bool { return !t.assigned(issue) || !issue.UpdatedAt.After(since) })
		if len(issues) > 0 || !more {
			return issues, cut, nil
		}
		// A host can count an issue updated in the second of from as after from,
		// so the next read starts just before cut.
		next := cut.Add(-time.Nanosecond)
		if !next.After(from) {
			return nil, time.Time{}, fmt.Errorf("%s: %s: %w", t.options.Name, repo, tracker.ErrCutInOneTime)
		}
		from = next
	}
}

func (t *Tracker) assigned(issue Issue) bool {
	return !issue.PR && issue.Open && hasLabel(issue.Labels, t.options.Label)
}

type labelChange struct {
	by tracker.User
	at time.Time
}

// labelChanges fails closed, with no changes, when the timeline is longer than
// the host reads.
func (t *Tracker) labelChanges(ctx context.Context, repo forge.RepoRef, number int) (map[string]labelChange, error) {
	events, err := t.host.LabelEvents(ctx, repo, number)
	if errors.Is(err, ErrLongTimeline) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	changes := map[string]labelChange{}
	for _, event := range events {
		if event.At.Before(changes[event.Key].at) {
			continue
		}
		change := labelChange{at: event.At}
		if event.On {
			change.by = event.By
		}
		changes[event.Key] = change
	}
	return changes, nil
}

func (t *Tracker) Start(ctx context.Context, reference, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	opened, err := t.host.SetOpen(ctx, repo, number, true)
	if err != nil {
		return err
	}
	labels := []string{t.options.Label}
	if t.options.InProgressLabel != "" {
		labels = append(labels, t.options.InProgressLabel)
	}
	if err := t.host.AddLabels(ctx, repo, number, labels); err != nil {
		return err
	}
	t.claim(ctx, repo, number, opened.Assignees)
	if opened.Status != "" {
		t.setStatus(ctx, repo, number, InProgress)
	}
	return t.comment(ctx, repo, number, startComment)
}

// A host drops an account it may not assign without an error, so the answer is
// checked. A claim that does not land is logged, never an error: the trigger
// label is what makes the issue Jidoka's.
func (t *Tracker) claim(ctx context.Context, repo forge.RepoRef, number int, assignees []string) {
	login := t.options.Assignee
	if login == "" || containsFold(assignees, login) {
		return
	}
	kept, err := t.host.Assign(ctx, repo, number, assignees, login)
	if err != nil {
		fmt.Fprintf(t.log(), "jidoka: %s: assign %s on %s#%d: %v\n", t.options.Name, login, repo, number, err)
		return
	}
	if !containsFold(kept, login) {
		t.cannotAssign.Do(func() {
			fmt.Fprintf(t.log(), "jidoka: %s: %s cannot assign %s on %s#%d, so issues do not show they are Jidoka's; it assigns only an account with write access to the repository\n", t.options.Name, t.options.Server, login, repo, number)
		})
	}
}

// A host ignores a status the caller may not set without an error, so the
// answer is checked. A status that does not land is logged, never an error.
func (t *Tracker) setStatus(ctx context.Context, repo forge.RepoRef, number int, status Status) {
	answer, err := t.host.SetStatus(ctx, repo, number, status)
	if err != nil {
		fmt.Fprintf(t.log(), "jidoka: %s: set the status of %s#%d to %s: %v\n", t.options.Name, repo, number, status, err)
		return
	}
	if answer.Status != "" && !strings.EqualFold(string(answer.Status), string(status)) {
		t.cannotSetStatus.Do(func() {
			fmt.Fprintf(t.log(), "jidoka: %s: %s did not set the status of %s#%d to %s; it ignores a status the token may not set, as in an archived or locked repository\n", t.options.Name, t.options.Server, repo, number, status)
		})
	}
}

func (t *Tracker) log() io.Writer {
	if t.options.Log == nil {
		return io.Discard
	}
	return t.options.Log
}

// A repository can have more labelled issues than its host lists. Replies then
// reads each issue with a comment that the list does not hold. The host caps the
// comments of one read, so it caps these reads too.
func (t *Tracker) Replies(ctx context.Context, since, until time.Time) ([]tracker.Reply, error) {
	var replies []tracker.Reply
	for _, repo := range t.repos {
		issues, more, err := t.host.Labelled(ctx, repo, t.options.Label, time.Time{})
		if err != nil {
			return nil, err
		}
		assigned := map[int]bool{}
		for _, issue := range issues {
			assigned[issue.Number] = t.assigned(issue)
		}
		if !more && !slices.ContainsFunc(issues, t.assigned) {
			continue
		}
		comments, err := t.host.Comments(ctx, repo, since, until)
		if err != nil {
			return nil, err
		}
		for _, comment := range comments {
			if (!until.IsZero() && comment.CreatedAt.After(until)) || !comment.CreatedAt.After(since) {
				continue
			}
			if comment.Author.ID == "" || strings.TrimSpace(comment.Body) == "" || forge.Marked(comment.Body) {
				continue
			}
			number, ok := issueNumber(comment.IssueURL)
			if !ok {
				continue
			}
			if _, listed := assigned[number]; !listed && more {
				issue, err := t.host.Issue(ctx, repo, number)
				if err != nil && !forge.IsNotFound(err) {
					return nil, err
				}
				assigned[number] = err == nil && t.assigned(issue)
			}
			if !assigned[number] {
				continue
			}
			reference := issueRef(repo, number)
			id := comment.ID
			// A comment's ID is only unique on its host.
			if scope := t.Scope(); scope != "" {
				id = scope + "/" + id
			}
			replies = append(replies, tracker.Reply{
				Key:       t.options.Name + ":" + reference,
				ID:        id,
				Issue:     reference,
				Author:    comment.Author,
				Body:      comment.Body,
				CreatedAt: comment.CreatedAt,
			})
		}
	}
	slices.SortStableFunc(replies, func(a, b tracker.Reply) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return replies, nil
}

// The host takes no key, so a repeat comments twice.
func (t *Tracker) Comment(ctx context.Context, reference, body, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	return t.comment(ctx, repo, number, body)
}

func (t *Tracker) comment(ctx context.Context, repo forge.RepoRef, number int, body string) error {
	return t.host.Comment(ctx, repo, number, forge.Mark(body))
}

func (t *Tracker) Review(ctx context.Context, reference, comment, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	t.setStatus(ctx, repo, number, InReview)
	return t.comment(ctx, repo, number, comment)
}

// The trigger label stays, so a reply runs the job again.
func (t *Tracker) Return(ctx context.Context, reference, comment, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	if err := t.handBack(ctx, repo, number); err != nil {
		return err
	}
	return t.comment(ctx, repo, number, comment)
}

// The trigger label stays, so a reply runs the job again.
func (t *Tracker) Fail(ctx context.Context, reference, reason, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	if err := t.handBack(ctx, repo, number); err != nil {
		return err
	}
	return t.comment(ctx, repo, number, "Jidoka's job failed: "+reason+"\n\nReply here to tell it what to change, and it will run again.")
}

func (t *Tracker) handBack(ctx context.Context, repo forge.RepoRef, number int) error {
	if err := t.stopProgress(ctx, repo, number); err != nil {
		return err
	}
	t.setStatus(ctx, repo, number, Todo)
	return nil
}

// The assignee stays, to record who did the work.
func (t *Tracker) Finish(ctx context.Context, reference, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	if err := t.host.RemoveLabel(ctx, repo, number, t.options.Label); err != nil {
		return err
	}
	if err := t.stopProgress(ctx, repo, number); err != nil {
		return err
	}
	closed, err := t.host.SetOpen(ctx, repo, number, false)
	if err != nil {
		return err
	}
	if closed.Status != "" && !strings.EqualFold(string(closed.Status), string(Done)) {
		t.setStatus(ctx, repo, number, Done)
	}
	return t.comment(ctx, repo, number, finishComment)
}

func (t *Tracker) stopProgress(ctx context.Context, repo forge.RepoRef, number int) error {
	if t.options.InProgressLabel == "" {
		return nil
	}
	return t.host.RemoveLabel(ctx, repo, number, t.options.InProgressLabel)
}

func (t *Tracker) States(ctx context.Context, references []string) (map[string]tracker.IssueState, error) {
	states := make(map[string]tracker.IssueState, len(references))
	for _, reference := range references {
		repo, number, err := t.parse(reference)
		if err != nil {
			return nil, err
		}
		found, err := t.host.Issue(ctx, repo, number)
		if forge.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		states[reference] = tracker.IssueState{Assigned: hasLabel(found.Labels, t.options.Label), Active: found.Open}
	}
	return states, nil
}

func (t *Tracker) repo(name string) (forge.RepoRef, error) {
	repo, err := forge.ParseRepo(name)
	if err != nil {
		return forge.RepoRef{}, fmt.Errorf("%s: %w", t.options.Name, err)
	}
	if repo.Host != t.options.Server {
		return forge.RepoRef{}, fmt.Errorf("%s: %s is not on %s", t.options.Name, name, t.options.Server)
	}
	return repo, nil
}

func (t *Tracker) parse(reference string) (forge.RepoRef, int, error) {
	name, text, ok := strings.Cut(reference, "#")
	number, err := strconv.Atoi(text)
	if !ok || err != nil || number <= 0 {
		return forge.RepoRef{}, 0, fmt.Errorf("%s: %q is not an issue", t.options.Name, reference)
	}
	repo, err := t.repo(name)
	return repo, number, err
}

func issueRef(repo forge.RepoRef, number int) string {
	return repo.String() + "#" + strconv.Itoa(number)
}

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

func hasLabel(labels []Label, name string) bool {
	return slices.ContainsFunc(labels, func(on Label) bool { return strings.EqualFold(on.Name, name) })
}

func containsFold(logins []string, login string) bool {
	return slices.ContainsFunc(logins, func(each string) bool { return strings.EqualFold(each, login) })
}
