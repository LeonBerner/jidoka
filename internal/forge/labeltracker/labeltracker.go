// Package labeltracker is the tracker of a code host whose issues a person
// hands to Jidoka with a label, such as GitHub's issues or a Forgejo's. It
// implements tracker.Tracker once. Each host gives it a Host: the few reads
// and writes of the host's issues that the label workflow needs.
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

// ErrLongTimeline means an issue has more label events than its host reads,
// so the newest change to a label may be among those left unread.
var ErrLongTimeline = errors.New("the timeline is longer than Jidoka reads")

// ErrNoTextHistory means a host does not say when an issue's text last changed.
var ErrNoTextHistory = errors.New("the host does not say when an issue's text changed")

// Status is where an issue stands on a host whose issues have a status, as
// GitHub's do.
type Status string

const (
	Todo       Status = "Todo"
	InProgress Status = "In progress"
	InReview   Status = "In review"
	Done       Status = "Done"
)

// Host is one code host's issues. Each call names a repository on the host,
// and an issue by its number. An issue the host does not have fails with an
// error forge.IsNotFound reads.
type Host interface {
	// Labelled lists the repository's issues that carry label and were
	// updated after since, or all of them when since is zero. It may list
	// pull requests and closed issues too: the tracker leaves them out.
	Labelled(ctx context.Context, repo forge.RepoRef, label string, since time.Time) ([]Issue, error)
	// NamedAt returns when each of the repository's labels took the name it
	// has now, by Label.Key, for a host whose label events show a label by
	// that name even from before a rename, as Forgejo's do. A host whose
	// events keep the name a label had then returns none.
	NamedAt(ctx context.Context, repo forge.RepoRef) (map[string]time.Time, error)
	// TextChangedAt returns when an issue's title or body last changed, zero when
	// neither did since it was opened, and ErrNoTextHistory on a host that does
	// not keep it. The tracker asks after it read the text, so it learns of a
	// change made since.
	TextChangedAt(ctx context.Context, repo forge.RepoRef, number int) (time.Time, error)
	// LabelEvents lists the labels put on and taken off an issue, oldest
	// first. It fails with ErrLongTimeline when there are more than it reads.
	LabelEvents(ctx context.Context, repo forge.RepoRef, number int) ([]LabelEvent, error)
	// Comments lists the comments on the repository's issues created after
	// since, oldest first. With until set, it may stop at the first one
	// created after until. It fails with tracker.ErrTooManyReplies when there
	// are more than it reads.
	Comments(ctx context.Context, repo forge.RepoRef, since, until time.Time) ([]Comment, error)
	// Issue reads an issue.
	Issue(ctx context.Context, repo forge.RepoRef, number int) (Issue, error)
	// SetOpen opens an issue, or closes it as completed, and returns it as it
	// is then.
	SetOpen(ctx context.Context, repo forge.RepoRef, number int, open bool) (Issue, error)
	// SetStatus sets an issue's status and returns the issue as it is then. A
	// host whose issues have no status does nothing and returns none.
	SetStatus(ctx context.Context, repo forge.RepoRef, number int, status Status) (Issue, error)
	// AddLabels puts labels on an issue.
	AddLabels(ctx context.Context, repo forge.RepoRef, number int, labels []string) error
	// RemoveLabel takes a label off an issue. A label not on it is no error.
	RemoveLabel(ctx context.Context, repo forge.RepoRef, number int, label string) error
	// Comment posts body on an issue.
	Comment(ctx context.Context, repo forge.RepoRef, number int, body string) error
	// Assign adds login to an issue's assignees, which are assignees now, and
	// returns the assignees the host kept. A host may drop an account it
	// cannot assign without an error.
	Assign(ctx context.Context, repo forge.RepoRef, number int, assignees []string, login string) ([]string, error)
}

// Issue is an issue as its host reports it.
type Issue struct {
	Number int
	Title  string
	Body   string
	// URL links to the issue on the host's web pages.
	URL  string
	Open bool
	// PR is set for a pull request, which a host may list among its issues.
	PR     bool
	Labels []Label
	// Author is who opened the issue.
	Author tracker.User
	// Assignees are the logins the issue is assigned to.
	Assignees []string
	// Status is the issue's status, or empty on a host with none.
	Status    Status
	UpdatedAt time.Time
}

// Label is a label on an issue.
type Label struct {
	Name string
	// Key is how the host's label events name the label: its ID, or its name
	// in lower case on a host whose events carry no ID.
	Key string
}

// LabelEvent is a label put on or taken off an issue.
type LabelEvent struct {
	Key string
	// On is whether the label went on.
	On bool
	// By is who did it. It is nobody when the account is gone.
	By tracker.User
	At time.Time
}

// Comment is a comment on an issue.
type Comment struct {
	// ID is the host's ID for the comment.
	ID string
	// IssueURL links to the issue the comment is on. It ends in
	// /issues/<number>.
	IssueURL string
	// Author is who wrote it. It is nobody when the account is gone.
	Author    tracker.User
	Body      string
	CreatedAt time.Time
}

// Options say which issues are Jidoka's. The adapter that owns the host sets
// Name, Server and Connect; the rest is the caller's configuration.
type Options struct {
	// Name is the tracker's job source, such as github.
	Name string
	// Server is the host the repositories are on, such as github.com.
	Server string
	// Connect says how to connect a repository Jidoka does not route to.
	Connect string
	// Repositories are the repositories watched, on Server.
	Repositories []string
	// Label is the trigger label: putting it on an issue hands the issue to
	// Jidoka.
	Label string
	// InProgressLabel, when set, is on an issue while its job runs.
	InProgressLabel string
	// Assignee is the login Start assigns each issue to, so the issue shows it
	// is Jidoka's. Empty assigns no one.
	Assignee string
	// Log hears of a claim or a status the host did not take.
	Log io.Writer
}

// Tracker is a host's issues as a tracker.Tracker. An issue is Jidoka's while
// it is open and carries the trigger label, and who put the label on last is
// read from the issue's label events.
type Tracker struct {
	host    Host
	options Options
	repos   []forge.RepoRef
	// cannotAssign and cannotSetStatus log each kind of refusal once.
	cannotAssign, cannotSetStatus sync.Once
}

var _ tracker.Tracker = (*Tracker)(nil)

// New returns the tracker of host's issues. It fails when a repository is not
// on options.Server.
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

// Scope is the host, as an issue's reference names it: empty on github.com,
// whose references name no host, so each Forgejo keeps its own cursors and
// jobs.
func (t *Tracker) Scope() string {
	if t.options.Server == forge.GitHubHost {
		return ""
	}
	return t.options.Server
}

// Unrouted says how to connect the issue's repository.
func (t *Tracker) Unrouted(reason string) string {
	return "Jidoka cannot start a job for this issue: " + reason + ".\n\n" + t.options.Connect
}

// Assignments lists the open issues carrying the trigger label and updated
// after since, oldest first, with who last put each label on and whether the
// issue's text changed since the trigger label went on. Who put a label on is
// nobody whenever it is not certain.
func (t *Tracker) Assignments(ctx context.Context, since time.Time) ([]tracker.Assignment, error) {
	var assignments []tracker.Assignment
	for _, repo := range t.repos {
		namedAt, err := t.host.NamedAt(ctx, repo)
		if err != nil {
			return nil, err
		}
		issues, err := t.labelled(ctx, repo, since)
		if err != nil {
			return nil, err
		}
		for _, issue := range issues {
			if !issue.UpdatedAt.After(since) {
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

// textSince says whether the text of an issue, as it was read, is what it was
// when the trigger label went on.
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
	// have come after it. One newer than the issue as it was read means the text
	// in hand is an older one.
	case !changed.Before(given.at) || changed.After(issue.UpdatedAt):
		return tracker.TextChanged, nil
	}
	return tracker.TextSame, nil
}

// labelled lists a repository's open issues that carry the trigger label.
func (t *Tracker) labelled(ctx context.Context, repo forge.RepoRef, since time.Time) ([]Issue, error) {
	found, err := t.host.Labelled(ctx, repo, t.options.Label, since)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(found, func(issue Issue) bool {
		return issue.PR || !issue.Open || !hasLabel(issue.Labels, t.options.Label)
	}), nil
}

// labelChange is the last time a label went on or came off an issue: by is
// who put it on, and nobody when it came off or the account is gone.
type labelChange struct {
	by tracker.User
	at time.Time
}

// labelChanges reads the last change to each label of an issue, by key. It
// fails closed, with no changes, when the timeline is longer than the host
// reads.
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

// Start opens the issue, puts the trigger and in-progress labels on, assigns
// Assignee, sets the status to In progress where the issue has one, and says
// Jidoka is on it.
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

// claim adds Assignee to the issue's assignees, unless it is one already. A
// host drops an account it may not assign without an error, so the answer is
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

// setStatus sets the issue's status. A host ignores a status the caller may
// not set without an error, so the answer is checked. A status that does not
// land is logged, never an error.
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

// Replies lists the comments people left on open issues carrying the trigger
// label, created after since and, unless until is zero, no later than until,
// oldest first. Jidoka's own comments carry its marker and are left out.
func (t *Tracker) Replies(ctx context.Context, since, until time.Time) ([]tracker.Reply, error) {
	var replies []tracker.Reply
	for _, repo := range t.repos {
		issues, err := t.labelled(ctx, repo, time.Time{})
		if err != nil {
			return nil, err
		}
		if len(issues) == 0 {
			continue
		}
		assigned := map[int]bool{}
		for _, issue := range issues {
			assigned[issue.Number] = true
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
			if !ok || !assigned[number] {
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

// Comment posts body on the issue with Jidoka's marker. The host takes no
// key, so a repeat comments twice.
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

// Review sets the status to In review and comments, because Jidoka opened a
// pull request for the issue.
func (t *Tracker) Review(ctx context.Context, reference, comment, _ string) error {
	repo, number, err := t.parse(reference)
	if err != nil {
		return err
	}
	t.setStatus(ctx, repo, number, InReview)
	return t.comment(ctx, repo, number, comment)
}

// Return hands the issue back with a comment, because the job ended with no
// pull request. The trigger label stays, so a reply runs the job again.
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

// Fail hands the issue back and says why the job failed. The trigger label
// stays, so a reply runs the job again.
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

// handBack takes the in-progress label off and sets the status back to Todo.
func (t *Tracker) handBack(ctx context.Context, repo forge.RepoRef, number int) error {
	if err := t.stopProgress(ctx, repo, number); err != nil {
		return err
	}
	t.setStatus(ctx, repo, number, Todo)
	return nil
}

// Finish takes Jidoka's labels off, closes the issue as completed and says
// why. The assignee stays, to record who did the work.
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

// States reads whether each issue still carries the trigger label and is
// still open. An issue the host no longer has is left out.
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

// repo parses a repository, which must be on Server.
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

// parse reads an issue reference: a repository, #, and the issue's number.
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

// issueNumber reads the number from a link to an issue, which ends in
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

func hasLabel(labels []Label, name string) bool {
	return slices.ContainsFunc(labels, func(on Label) bool { return strings.EqualFold(on.Name, name) })
}

func containsFold(logins []string, login string) bool {
	return slices.ContainsFunc(logins, func(each string) bool { return strings.EqualFold(each, login) })
}
