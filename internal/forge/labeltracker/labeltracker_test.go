package labeltracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	trackerport "github.com/LeonBerner/jidoka/internal/tracker"
)

const (
	trigger    = "jidoka"
	inProgress = "jidoka: working"
	repo       = "code.test/owner/app"
)

var start = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// at is seconds after start.
func at(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }

// memIssue is one issue on the in-memory host.
type memIssue struct {
	Issue
	events   []LabelEvent
	comments []Comment
	// textChangedAt is when its title or body last changed.
	textChangedAt time.Time
	// long makes the issue's timeline longer than the host reads.
	long bool
}

// memHost is a host's issues in memory. A label's key is its name in lower
// case, unless renamed holds the key it had under another name.
type memHost struct {
	issues map[string]*memIssue
	// namedAt is when each label took its name, by key.
	namedAt map[string]time.Time
	// statuses says whether issues have a status; ignoreStatus drops every
	// status write without an error.
	statuses, ignoreStatus bool
	// assignable are the logins the host assigns. It drops any other.
	assignable []string
	// tooManyComments fails a read of comments with ErrTooManyReplies.
	tooManyComments bool
	// noTextHistory fails a read of when an issue's text changed.
	noTextHistory bool
	calls         []string
}

func newMemHost() *memHost {
	return &memHost{issues: map[string]*memIssue{}, assignable: []string{"jidoka", "alice"}}
}

func (h *memHost) key(repo forge.RepoRef, number int) string { return issueRef(repo, number) }

func (h *memHost) find(repo forge.RepoRef, number int) (*memIssue, error) {
	issue, ok := h.issues[h.key(repo, number)]
	if !ok {
		return nil, forge.Classify(forge.NotFound, fmt.Errorf("no issue %s#%d", repo, number))
	}
	return issue, nil
}

// add opens an issue on repository name, updated at updated.
func (h *memHost) add(name string, number int, title string, updated time.Time) *memIssue {
	ref, err := forge.ParseRepo(name)
	if err != nil {
		panic(err)
	}
	issue := &memIssue{Issue: Issue{Author: trackerport.User{ID: "opener"}, Number: number, Title: title, Body: "About " + title, Open: true, UpdatedAt: updated,
		URL: "https://" + ref.Host + "/" + ref.Path() + "/issues/" + strconv.Itoa(number)}}
	h.issues[h.key(ref, number)] = issue
	return issue
}

// label has by put a label on the issue, or take it off.
func (h *memHost) label(issue *memIssue, by, name string, on bool, when time.Time) {
	key := strings.ToLower(name)
	issue.Labels = slices.DeleteFunc(issue.Labels, func(each Label) bool { return each.Key == key })
	if on {
		issue.Labels = append(issue.Labels, Label{Name: name, Key: key})
	}
	issue.events = append(issue.events, LabelEvent{Key: key, On: on, By: trackerport.User{ID: by}, At: when})
}

// comment has author comment on the issue.
func (h *memHost) comment(issue *memIssue, author, body string, when time.Time) {
	issue.comments = append(issue.comments, Comment{ID: strconv.Itoa(100 + len(issue.comments)), IssueURL: issue.URL, Author: trackerport.User{ID: author}, Body: body, CreatedAt: when})
}

func (h *memHost) Labelled(_ context.Context, repo forge.RepoRef, label string, since time.Time) ([]Issue, error) {
	h.calls = append(h.calls, "labelled "+repo.String())
	var found []Issue
	for key, issue := range h.issues {
		if strings.HasPrefix(key, repo.String()+"#") && hasLabel(issue.Labels, label) && (since.IsZero() || issue.UpdatedAt.After(since)) {
			found = append(found, issue.Issue)
		}
	}
	return found, nil
}

func (h *memHost) NamedAt(context.Context, forge.RepoRef) (map[string]time.Time, error) {
	return h.namedAt, nil
}

func (h *memHost) TextChangedAt(_ context.Context, repo forge.RepoRef, number int) (time.Time, error) {
	if h.noTextHistory {
		return time.Time{}, ErrNoTextHistory
	}
	issue, err := h.find(repo, number)
	if err != nil {
		return time.Time{}, err
	}
	return issue.textChangedAt, nil
}

func (h *memHost) LabelEvents(_ context.Context, repo forge.RepoRef, number int) ([]LabelEvent, error) {
	issue, err := h.find(repo, number)
	if err != nil {
		return nil, err
	}
	if issue.long {
		return issue.events, ErrLongTimeline
	}
	return issue.events, nil
}

func (h *memHost) Comments(_ context.Context, repo forge.RepoRef, since, _ time.Time) ([]Comment, error) {
	h.calls = append(h.calls, "comments "+repo.String())
	if h.tooManyComments {
		return nil, fmt.Errorf("more comments than read: %w", trackerport.ErrTooManyReplies)
	}
	var found []Comment
	for key, issue := range h.issues {
		if strings.HasPrefix(key, repo.String()+"#") {
			for _, comment := range issue.comments {
				if comment.CreatedAt.After(since) {
					found = append(found, comment)
				}
			}
		}
	}
	slices.SortFunc(found, func(a, b Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return found, nil
}

func (h *memHost) Issue(_ context.Context, repo forge.RepoRef, number int) (Issue, error) {
	issue, err := h.find(repo, number)
	if err != nil {
		return Issue{}, err
	}
	return issue.Issue, nil
}

func (h *memHost) SetOpen(_ context.Context, repo forge.RepoRef, number int, open bool) (Issue, error) {
	issue, err := h.find(repo, number)
	if err != nil {
		return Issue{}, err
	}
	issue.Open = open
	if !open && h.statuses {
		issue.Status = Done
	}
	return issue.Issue, nil
}

func (h *memHost) SetStatus(_ context.Context, repo forge.RepoRef, number int, status Status) (Issue, error) {
	h.calls = append(h.calls, "status "+string(status))
	issue, err := h.find(repo, number)
	if err != nil || !h.statuses {
		return Issue{}, err
	}
	if !h.ignoreStatus {
		issue.Status = status
	}
	return issue.Issue, nil
}

func (h *memHost) AddLabels(_ context.Context, repo forge.RepoRef, number int, labels []string) error {
	issue, err := h.find(repo, number)
	if err != nil {
		return err
	}
	for _, name := range labels {
		h.label(issue, "bot", name, true, start)
	}
	return nil
}

func (h *memHost) RemoveLabel(_ context.Context, repo forge.RepoRef, number int, label string) error {
	issue, err := h.find(repo, number)
	if err != nil {
		return err
	}
	if hasLabel(issue.Labels, label) {
		h.label(issue, "bot", label, false, start)
	}
	return nil
}

func (h *memHost) Comment(_ context.Context, repo forge.RepoRef, number int, body string) error {
	issue, err := h.find(repo, number)
	if err != nil {
		return err
	}
	h.comment(issue, "bot", body, start)
	return nil
}

func (h *memHost) Assign(_ context.Context, repo forge.RepoRef, number int, assignees []string, login string) ([]string, error) {
	h.calls = append(h.calls, "assign "+login)
	issue, err := h.find(repo, number)
	if err != nil {
		return nil, err
	}
	issue.Assignees = slices.Clone(assignees)
	if slices.Contains(h.assignable, login) {
		issue.Assignees = append(issue.Assignees, login)
	}
	return issue.Assignees, nil
}

func newTracker(t *testing.T, host *memHost, change func(*Options)) (*Tracker, *bytes.Buffer) {
	t.Helper()
	log := &bytes.Buffer{}
	options := Options{Name: "code", Server: "code.test", Connect: "Connect it.", Repositories: []string{repo, "code.test/owner/lib"},
		Label: trigger, InProgressLabel: inProgress, Assignee: "jidoka", Log: log}
	if change != nil {
		change(&options)
	}
	tracker, err := New(host, options)
	if err != nil {
		t.Fatal(err)
	}
	return tracker, log
}

func comments(issue *memIssue) []string {
	var bodies []string
	for _, comment := range issue.comments {
		bodies = append(bodies, comment.Body)
	}
	return bodies
}

func labelNames(issue *memIssue) []string {
	var names []string
	for _, label := range issue.Labels {
		names = append(names, label.Name)
	}
	return names
}

// Who put the trigger label on last is the assignment's actor, and who put
// each label on is the label's. Whenever that is not certain it is empty:
// no event, an account that is gone, a label that came off last, a timeline
// too long to read or a label renamed after it went on.
func TestAssignmentsSayWhoLastPutEachLabelOn(t *testing.T) {
	host := newMemHost()
	given := host.add(repo, 1, "Fix the toasts", at(5))
	host.label(given, "alice", "Jidoka", true, at(1))
	host.label(given, "bob", "pipeline:fast", true, at(2))
	host.label(given, "eve", "bug", true, at(3))
	relabelled := host.add(repo, 2, "Relabelled", at(6))
	host.label(relabelled, "alice", trigger, true, at(1))
	host.label(relabelled, "alice", trigger, false, at(2))
	host.label(relabelled, "eve", trigger, true, at(2))
	stale := host.add(repo, 3, "Came off last", at(7))
	host.label(stale, "alice", trigger, true, at(1))
	stale.events = append(stale.events, LabelEvent{Key: trigger, By: trackerport.User{ID: "alice"}, At: at(2)})
	unknown := host.add(repo, 4, "No event", at(8))
	unknown.Labels = []Label{{Name: trigger, Key: trigger}}
	gone := host.add(repo, 5, "Account gone", at(9))
	host.label(gone, "", trigger, true, at(1))
	long := host.add(repo, 6, "Too long to read", at(10))
	host.label(long, "alice", trigger, true, at(1))
	long.long = true
	renamed := host.add(repo, 7, "Renamed after it went on", at(11))
	host.label(renamed, "alice", "triage", true, at(1))
	renamed.Labels = []Label{{Name: trigger, Key: "triage"}}
	host.namedAt = map[string]time.Time{"triage": at(3)}
	onLib := host.add("code.test/owner/lib", 1, "Elsewhere", at(4))
	host.label(onLib, "alice", trigger, true, at(1))
	// Left out: a pull request, a closed issue, an issue without the label,
	// and one not updated since.
	pr := host.add(repo, 8, "A pull request", at(12))
	host.label(pr, "alice", trigger, true, at(1))
	pr.PR = true
	closed := host.add(repo, 9, "Closed", at(12))
	host.label(closed, "alice", trigger, true, at(1))
	closed.Open = false
	host.label(host.add(repo, 10, "Unlabelled", at(12)), "alice", "bug", true, at(1))
	old := host.add(repo, 11, "Old", at(0))
	host.label(old, "alice", trigger, true, at(0))

	tracker, _ := newTracker(t, host, nil)
	assignments, err := tracker.Assignments(t.Context(), at(0))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, assignment := range assignments {
		got = append(got, assignment.Identifier+" by "+assignment.Actor.ID)
	}
	want := []string{
		"code.test/owner/lib#1 by alice", "code.test/owner/app#1 by alice", "code.test/owner/app#2 by eve",
		"code.test/owner/app#3 by ", "code.test/owner/app#4 by ", "code.test/owner/app#5 by ",
		"code.test/owner/app#6 by ", "code.test/owner/app#7 by ",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("assignments = %q, want %q", got, want)
	}
	first := assignments[1]
	wantFirst := trackerport.Assignment{
		Key: "code:code.test/owner/app#1", Issue: "code.test/owner/app#1", Identifier: "code.test/owner/app#1",
		Title: "Fix the toasts", Body: "About Fix the toasts", URL: "https://code.test/owner/app/issues/1", Repo: repo,
		Labels: []trackerport.Label{{Name: "Jidoka", By: trackerport.User{ID: "alice"}}, {Name: "pipeline:fast", By: trackerport.User{ID: "bob"}}, {Name: "bug", By: trackerport.User{ID: "eve"}}},
		Actor:  trackerport.User{ID: "alice"}, Author: trackerport.User{ID: "opener"}, Text: trackerport.TextSame, GivenAt: at(1), UpdatedAt: at(5),
	}
	if fmt.Sprint(first) != fmt.Sprint(wantFirst) {
		t.Fatalf("assignment = %+v\nwant %+v", first, wantFirst)
	}
}

// Start reopens the issue, puts Jidoka's labels on, assigns Jidoka next to
// its assignees, moves its status and says Jidoka is on it. A rerun's start
// claims it no second time.
func TestStartTakesTheIssue(t *testing.T) {
	host := newMemHost()
	host.statuses = true
	issue := host.add(repo, 1, "Ship it", at(1))
	issue.Open, issue.Assignees, issue.Status = false, []string{"alice"}, Todo
	tracker, _ := newTracker(t, host, nil)
	for range 2 {
		if err := tracker.Start(t.Context(), "code.test/owner/app#1", "key"); err != nil {
			t.Fatal(err)
		}
	}
	if !issue.Open || !slices.Equal(labelNames(issue), []string{trigger, inProgress}) || !slices.Equal(issue.Assignees, []string{"alice", "jidoka"}) || issue.Status != InProgress {
		t.Fatalf("issue = %+v", issue.Issue)
	}
	if got := strings.Count(strings.Join(host.calls, "\n"), "assign jidoka"); got != 1 {
		t.Fatalf("assigned %d times: %q", got, host.calls)
	}
	bodies := comments(issue)
	if len(bodies) != 2 || !strings.HasPrefix(bodies[0], startComment) || !strings.HasSuffix(bodies[0], "\n\n"+forge.Marker) {
		t.Fatalf("comments = %q", bodies)
	}
}

// A claim or a status the host does not take is logged once for the tracker,
// and the milestone still lands. Without an account to claim with, or on a
// host with no statuses, the start asks for neither.
func TestStartLogsOnceWhatTheHostDoesNotTake(t *testing.T) {
	host := newMemHost()
	host.statuses, host.ignoreStatus, host.assignable = true, true, nil
	for number := range 2 {
		host.add(repo, number+1, "Issue", at(1)).Status = Todo
	}
	tracker, log := newTracker(t, host, nil)
	for _, reference := range []string{"code.test/owner/app#1", "code.test/owner/app#2"} {
		if err := tracker.Start(t.Context(), reference, ""); err != nil {
			t.Fatal(err)
		}
		if err := tracker.Review(t.Context(), reference, "A pull request.", ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"cannot assign jidoka", "did not set the status"} {
		if got := strings.Count(log.String(), want); got != 1 {
			t.Fatalf("logged %q %d times:\n%s", want, got, log)
		}
	}
	if issue := host.issues["code.test/owner/app#1"]; len(issue.comments) != 2 || issue.Status != Todo {
		t.Fatalf("issue = %+v, comments %q", issue.Issue, comments(issue))
	}

	quiet := newMemHost()
	quiet.add(repo, 1, "Issue", at(1))
	tracker, _ = newTracker(t, quiet, func(options *Options) { options.Assignee = "" })
	if err := tracker.Start(t.Context(), "code.test/owner/app#1", ""); err != nil {
		t.Fatal(err)
	}
	if len(quiet.calls) != 0 {
		t.Fatalf("calls = %q: want no claim and no status", quiet.calls)
	}
}

// The milestones after the start: a pull request moves the issue to In
// review, a job that ends with none or fails hands it back with the trigger
// label kept, and a merge takes Jidoka's labels off and closes it as done.
func TestMilestonesMoveTheIssue(t *testing.T) {
	host := newMemHost()
	host.statuses = true
	issue := host.add(repo, 1, "Ship it", at(1))
	tracker, _ := newTracker(t, host, nil)
	ctx, reference := t.Context(), "code.test/owner/app#1"
	check := func(step string, status Status, labels []string, open bool, said string) {
		t.Helper()
		bodies := comments(issue)
		if issue.Status != status || !slices.Equal(labelNames(issue), labels) || issue.Open != open || !strings.Contains(bodies[len(bodies)-1], said) {
			t.Fatalf("after %s: issue = %+v, comments = %q", step, issue.Issue, bodies)
		}
	}
	if err := tracker.Start(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Review(ctx, reference, "Jidoka opened a pull request.", ""); err != nil {
		t.Fatal(err)
	}
	check("review", InReview, []string{trigger, inProgress}, true, "Jidoka opened a pull request.")
	if err := tracker.Return(ctx, reference, "Nothing to change.", ""); err != nil {
		t.Fatal(err)
	}
	check("return", Todo, []string{trigger}, true, "Nothing to change.")
	if err := tracker.Start(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Fail(ctx, reference, "Tests failed in pkg/foo", ""); err != nil {
		t.Fatal(err)
	}
	check("fail", Todo, []string{trigger}, true, "Jidoka's job failed: Tests failed in pkg/foo")
	if err := tracker.Start(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Finish(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	check("finish", Done, nil, false, finishComment)
	if err := tracker.Comment(ctx, reference, "Hello.\n", ""); err != nil {
		t.Fatal(err)
	}
	if bodies := comments(issue); bodies[len(bodies)-1] != "Hello.\n\n"+forge.Marker {
		t.Fatalf("comment = %q", bodies[len(bodies)-1])
	}
}

// A reply is a person's comment on an open issue that carries the trigger
// label, in the span asked for. Jidoka's own comments, empty ones and those
// of an account that is gone are not replies. A repository with no issue of
// Jidoka's is not read.
func TestRepliesComeOnlyFromIssuesJidokaHas(t *testing.T) {
	host := newMemHost()
	mine := host.add(repo, 1, "Mine", at(1))
	host.label(mine, "alice", trigger, true, at(1))
	host.comment(mine, "alice", "Before the span.", at(1))
	host.comment(mine, "alice", "Use the mock clock.", at(3))
	host.comment(mine, "bot", "Jidoka started a job.\n\n"+forge.Marker, at(3))
	host.comment(mine, "alice", "  ", at(3))
	host.comment(mine, "", "From an account that is gone.", at(3))
	host.comment(mine, "mallory", "After the span.", at(9))
	closed := host.add(repo, 2, "Closed", at(1))
	host.label(closed, "alice", trigger, true, at(1))
	closed.Open = false
	host.comment(closed, "alice", "On a closed issue.", at(3))
	unlabelled := host.add(repo, 3, "Unlabelled", at(1))
	host.comment(unlabelled, "alice", "On an issue that is not Jidoka's.", at(3))
	host.comment(host.add("code.test/owner/lib", 1, "Not Jidoka's", at(1)), "alice", "Unread.", at(3))

	tracker, _ := newTracker(t, host, nil)
	replies, err := tracker.Replies(t.Context(), at(2), at(8))
	if err != nil {
		t.Fatal(err)
	}
	want := []trackerport.Reply{{Key: "code:code.test/owner/app#1", ID: "code.test/101", Issue: "code.test/owner/app#1", Author: trackerport.User{ID: "alice"}, Body: "Use the mock clock.", CreatedAt: at(3)}}
	if !slices.Equal(replies, want) {
		t.Fatalf("replies = %+v\nwant %+v", replies, want)
	}
	if slices.Contains(host.calls, "comments code.test/owner/lib") {
		t.Fatalf("read the comments of a repository with no issue of Jidoka's: %q", host.calls)
	}
	host.tooManyComments = true
	if _, err := tracker.Replies(t.Context(), at(2), time.Time{}); !errors.Is(err, trackerport.ErrTooManyReplies) {
		t.Fatalf("err = %v, want ErrTooManyReplies", err)
	}
}

// An issue is assigned while it carries the trigger label and active while
// it is open. One the host no longer has is left out.
func TestStatesReadTheTriggerLabelAndWhetherTheIssueIsOpen(t *testing.T) {
	host := newMemHost()
	host.label(host.add(repo, 1, "Going", at(1)), "alice", trigger, true, at(1))
	host.add(repo, 2, "Label taken off", at(1))
	closed := host.add(repo, 3, "Closed", at(1))
	host.label(closed, "alice", trigger, true, at(1))
	closed.Open = false
	tracker, _ := newTracker(t, host, nil)
	states, err := tracker.States(t.Context(), []string{"code.test/owner/app#1", "code.test/owner/app#2", "code.test/owner/app#3", "code.test/owner/app#4"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]trackerport.IssueState{
		"code.test/owner/app#1": {Assigned: true, Active: true},
		"code.test/owner/app#2": {Assigned: false, Active: true},
		"code.test/owner/app#3": {Assigned: true, Active: false},
	}
	if fmt.Sprint(states) != fmt.Sprint(want) {
		t.Fatalf("states = %+v", states)
	}
	if _, err := tracker.States(t.Context(), []string{"elsewhere.test/owner/app#1"}); err == nil {
		t.Fatal("read an issue on another host")
	}
}

// A tracker on github.com names no scope, as a reference there names no
// host; one elsewhere is scoped to its host. A repository on another host is
// refused, and an unrouted issue is told how to connect its repository.
func TestTheServerScopesTheTracker(t *testing.T) {
	github, err := New(newMemHost(), Options{Name: "github", Server: forge.GitHubHost, Repositories: []string{"owner/app"}})
	if err != nil || github.Scope() != "" {
		t.Fatalf("scope = %q, err = %v", github.Scope(), err)
	}
	if _, err := New(newMemHost(), Options{Name: "code", Server: "code.test", Repositories: []string{"owner/app"}}); err == nil {
		t.Fatal("watched a repository on github.com from code.test")
	}
	tracker, _ := newTracker(t, newMemHost(), nil)
	if tracker.Scope() != "code.test" || tracker.Unrouted(`repository "x" is not connected`) != "Jidoka cannot start a job for this issue: repository \"x\" is not connected.\n\nConnect it." {
		t.Fatalf("scope = %q, unrouted = %q", tracker.Scope(), tracker.Unrouted("x"))
	}
}

// A label covers the text it was put on. A change after it, or in the same
// second, or since the issue was read, is not covered, and a host that keeps no
// history says nothing.
func TestAssignmentsSayWhetherTheTextChangedSinceTheLabel(t *testing.T) {
	for _, test := range []struct {
		name      string
		changed   time.Time
		noHistory bool
		by        string
		want      trackerport.Text
	}{
		{name: "never changed", by: "alice", want: trackerport.TextSame},
		{name: "changed before the label", changed: at(9), by: "alice", want: trackerport.TextSame},
		{name: "changed in the label's second", changed: at(10), by: "alice", want: trackerport.TextChanged},
		{name: "changed after the label", changed: at(11), by: "alice", want: trackerport.TextChanged},
		{name: "changed after the read", changed: at(30), by: "alice", want: trackerport.TextChanged},
		{name: "no history", noHistory: true, by: "alice", want: trackerport.TextUnknown},
		{name: "nobody known labelled it", by: "", want: trackerport.TextUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			host := newMemHost()
			host.noTextHistory = test.noHistory
			issue := host.add(repo, 1, "Fix it", at(20))
			issue.textChangedAt = test.changed
			host.label(issue, test.by, trigger, true, at(10))
			tracker, _ := newTracker(t, host, nil)
			assignments, err := tracker.Assignments(t.Context(), start)
			if err != nil || len(assignments) != 1 || assignments[0].Text != test.want {
				t.Fatalf("assignments = %+v, %v; want text %d", assignments, err, test.want)
			}
		})
	}
}
