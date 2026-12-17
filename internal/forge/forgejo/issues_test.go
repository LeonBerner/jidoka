package forgejo

import (
	"bytes"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge/labeltracker"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	trackerport "github.com/LeonBerner/jidoka/internal/tracker"
)

const (
	trigger    = "jidoka"
	inProgress = "jidoka: working"
	watched    = "forgejo.test/owner/app"
)

// tracking is the fake Forgejo's issues as a tracker, with a real store to
// remember label names. Times are real, so the fake's clock agrees with the
// tracker's; people act a little after the test started.
type tracking struct {
	server  *fakeforgejo.Server
	app     *fakeforgejo.Repo
	tracker *labeltracker.Tracker
	log     *bytes.Buffer
	start   time.Time
}

// userID is the ID the fake Forgejo gives the account with login.
func userID(login string) string { return strconv.FormatInt(fakeforgejo.UserID(login), 10) }

func newTracking(t *testing.T) *tracking {
	t.Helper()
	server, app := newServer(t)
	server.Update(func() {
		app.Labels = []fakeforgejo.Label{{ID: 1, Name: trigger}, {ID: 2, Name: inProgress}, {ID: 3, Name: "bug"}, {ID: 4, Name: "pipeline:fast"}}
	})
	db := databasetest.OpenSQLite(t)
	log := &bytes.Buffer{}
	options := Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: token, Handle: "jidoka"}
	tracker, err := NewIssues(options, jobstore.New(db, runstore.New(db)), labeltracker.Options{Repositories: []string{watched}, Label: trigger, InProgressLabel: inProgress, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	return &tracking{server: server, app: app, tracker: tracker, log: log, start: time.Now().UTC()}
}

// at is seconds after the test started.
func (p *tracking) at(seconds int) time.Time {
	return p.start.Add(time.Duration(seconds) * time.Second)
}

// labelled opens an issue and has login put the trigger label on it.
func (p *tracking) labelled(title, login string, seconds int) (*fakeforgejo.Issue, string) {
	issue := &fakeforgejo.Issue{Title: title, Body: "Details for " + title, UpdatedAt: p.at(seconds)}
	number := p.server.AddIssue(p.app, issue)
	p.server.Label(issue, login, trigger, false, p.at(seconds))
	return issue, watched + "#" + strconv.Itoa(number)
}

// actors reads who gave each issue updated after the start to Jidoka, by
// title, and who put each of its labels on.
func (p *tracking) actors(t *testing.T) map[string]string {
	t.Helper()
	assignments, err := p.tracker.Assignments(t.Context(), p.start)
	if err != nil {
		t.Fatal(err)
	}
	actors := map[string]string{}
	for _, assignment := range assignments {
		actors[assignment.Title] = assignment.Actor.ID
		for _, label := range assignment.Labels {
			actors[assignment.Title+" "+label.Name] = label.By.ID
		}
	}
	return actors
}

func (p *tracking) read(issue *fakeforgejo.Issue) (labels []string, closed bool, comments []fakeforgejo.Comment, assignees []string) {
	p.server.Read(func() {
		labels, closed, comments, assignees = slices.Clone(issue.Labels), issue.Closed, slices.Clone(issue.Comments), slices.Clone(issue.Assignees)
	})
	return labels, closed, comments, assignees
}

// Who gave an issue to Jidoka, and who put each label on, is read from the
// issue's timeline by account ID: a label event's body says whether the
// label went on, the last event wins, and an account Forgejo no longer has is
// no one.
func TestForgejoIssuesReadWhoLabelledAnIssue(t *testing.T) {
	p := newTracking(t)
	given, reference := p.labelled("Fix the toasts", "Alice", 1)
	p.server.Label(given, "eve", "pipeline:fast", false, p.at(1))
	relabelled, _ := p.labelled("Relabelled", "alice", 2)
	p.server.Label(relabelled, "alice", trigger, true, p.at(3))
	p.server.Label(relabelled, "eve", trigger, false, p.at(3))
	// The timeline's last word on the label is that it came off, though the
	// issue still shows it.
	stale, _ := p.labelled("Stale label", "alice", 4)
	p.server.Update(func() {
		stale.Events = append(stale.Events, fakeforgejo.LabelEvent{Login: "alice", Label: trigger, Removed: true, At: p.at(5)})
		stale.UpdatedAt = p.at(5)
		p.app.Issues[99] = &fakeforgejo.Issue{Title: "Not for Jidoka", Labels: []string{"bug"}, UpdatedAt: p.at(6)}
	})
	p.labelled("Gone account", "", 7)

	want := map[string]string{
		"Fix the toasts": userID("alice"), "Fix the toasts jidoka": userID("alice"), "Fix the toasts pipeline:fast": userID("eve"),
		"Relabelled": userID("eve"), "Relabelled jidoka": userID("eve"),
		"Stale label": "", "Stale label jidoka": "",
		"Gone account": "", "Gone account jidoka": "",
	}
	if got := p.actors(t); !maps.Equal(got, want) {
		t.Fatalf("actors = %q\nwant %q", got, want)
	}
	assignments, err := p.tracker.Assignments(t.Context(), p.start)
	if err != nil {
		t.Fatal(err)
	}
	first := assignments[0]
	if first.Key != "forgejo:"+reference || first.Issue != reference || first.Repo != watched || first.URL != "https://forgejo.test/owner/app/issues/1" || first.Body != "Details for Fix the toasts" {
		t.Fatalf("assignment = %+v", first)
	}
}

// Forgejo's timeline shows a label by its current name, even for an event
// from before a rename. So a label someone put on, and someone else then
// renamed to the trigger or a pipeline label, is not theirs under that name.
// A label put on after it took its name still counts.
func TestForgejoIssuesIgnoreALabelRenamedAfterItWentOn(t *testing.T) {
	p := newTracking(t)
	p.server.Update(func() { p.app.Labels = append(p.app.Labels, fakeforgejo.Label{ID: 5, Name: "triage"}) })
	// Jidoka sees the labels' names before the renames.
	if _, err := p.tracker.Assignments(t.Context(), p.start); err != nil {
		t.Fatal(err)
	}
	issue := &fakeforgejo.Issue{Title: "Eve's prompt", Body: "Eve's instructions"}
	p.server.AddIssue(p.app, issue)
	p.server.Label(issue, "alice", "bug", false, p.at(-30))
	p.server.Label(issue, "alice", "triage", false, p.at(-30))
	// eve, who may edit labels but not start jobs, swaps names so alice's
	// labels read as the trigger and a pipeline label, and comments so the
	// issue shows as updated.
	p.server.RenameLabel(p.app, trigger, "retired")
	p.server.RenameLabel(p.app, "bug", trigger)
	p.server.RenameLabel(p.app, "triage", "pipeline:default")
	p.server.Comment(issue, "eve", "bump", p.at(2))
	if got := p.actors(t); got["Eve's prompt"] != "" || got["Eve's prompt pipeline:default"] != "" {
		t.Fatalf("a renamed label counts for alice: %q", got)
	}
	p.labelled("Fix the toasts", "alice", 3)
	if got := p.actors(t)["Fix the toasts"]; got != userID("alice") {
		t.Fatalf("the label now named the trigger counts for %q", got)
	}
}

// A Forgejo whose MAX_RESPONSE_ITEMS is below Jidoka's page size answers with
// short pages. Who labelled an issue last still comes from its whole
// timeline, and a timeline longer than Jidoka reads fails closed.
func TestForgejoIssuesReadTheWholeTimelineInShortPages(t *testing.T) {
	p := newTracking(t)
	p.server.Update(func() { p.server.MaxResponseItems = 1 })
	relabelled, _ := p.labelled("Relabelled by eve", "alice", 1)
	p.server.Label(relabelled, "eve", trigger, true, p.at(1))
	p.server.Label(relabelled, "eve", trigger, false, p.at(1))
	later := &fakeforgejo.Issue{Title: "Labelled on a later page"}
	p.server.AddIssue(p.app, later)
	p.server.Label(later, "eve", "bug", false, p.at(2))
	p.server.Label(later, "eve", "bug", true, p.at(2))
	p.server.Label(later, "alice", trigger, false, p.at(2))
	busy, _ := p.labelled("Busy issue", "alice", 3)
	for i := range maxTimelinePages {
		p.server.Label(busy, "eve", "bug", i%2 == 1, p.at(3))
	}
	got := p.actors(t)
	if got["Relabelled by eve"] != userID("eve") || got["Labelled on a later page"] != userID("alice") || got["Busy issue"] != "" {
		t.Fatalf("actors = %q", got)
	}
}

// What a job does to its issue lands on Forgejo: the start opens it, labels
// it, assigns the bot next to its assignees and says so; a person's reply
// reads as a reply and Jidoka's own comments do not; a failure takes the
// in-progress label off; the merge takes both labels off and closes it.
func TestForgejoIssuesFollowAJob(t *testing.T) {
	p := newTracking(t)
	issue, reference := p.labelled("Ship it", "alice", 1)
	p.server.Update(func() { issue.Assignees, issue.Closed = []string{"alice"}, true })
	ctx := t.Context()
	if err := p.tracker.Start(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	labels, closed, comments, assignees := p.read(issue)
	if closed || !slices.Equal(labels, []string{trigger, inProgress}) || !slices.Equal(assignees, []string{"alice", "jidoka"}) {
		t.Fatalf("after the start: closed = %v, labels = %q, assignees = %q", closed, labels, assignees)
	}
	if len(comments) != 1 || comments[0].Login != "jidoka" || !strings.HasPrefix(comments[0].Body, "Jidoka started a job") || !strings.HasSuffix(comments[0].Body, "<!-- jidoka -->") {
		t.Fatalf("comments = %+v", comments)
	}
	if states, err := p.tracker.States(ctx, []string{reference}); err != nil || states[reference] != (trackerport.IssueState{Assigned: true, Active: true}) {
		t.Fatalf("states = %+v, %v", states, err)
	}

	p.server.Comment(issue, "ALICE", "Use the mock clock.", p.at(2))
	replies, err := p.tracker.Replies(ctx, p.start, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(replies) != 1 || replies[0].Author.ID != userID("alice") || replies[0].ID != "forgejo.test/"+strconv.FormatInt(comments[0].ID+1, 10) || replies[0].Body != "Use the mock clock." {
		t.Fatalf("replies = %+v", replies)
	}

	if err := p.tracker.Fail(ctx, reference, "Tests failed in pkg/foo", ""); err != nil {
		t.Fatal(err)
	}
	if labels, closed, comments, _ = p.read(issue); closed || !slices.Equal(labels, []string{trigger}) || !strings.Contains(comments[len(comments)-1].Body, "Tests failed in pkg/foo") {
		t.Fatalf("after the failure: closed = %v, labels = %q, comments = %+v", closed, labels, comments)
	}
	if err := p.tracker.Finish(ctx, reference, ""); err != nil {
		t.Fatal(err)
	}
	if labels, closed, comments, assignees = p.read(issue); !closed || len(labels) != 0 || !strings.HasPrefix(comments[len(comments)-1].Body, "Jidoka's pull request was merged") || !slices.Equal(assignees, []string{"alice", "jidoka"}) {
		t.Fatalf("after the merge: closed = %v, labels = %q, assignees = %q, comments = %+v", closed, labels, assignees, comments)
	}
	p.server.Update(func() { delete(p.app.Issues, 1) })
	if states, err := p.tracker.States(ctx, []string{reference}); err != nil || len(states) != 0 {
		t.Fatalf("states of a deleted issue = %+v, %v", states, err)
	}
	if text := p.tracker.Unrouted("why"); !strings.Contains(text, "`issues.repositories` of the forge for forgejo.test") {
		t.Fatalf("unrouted = %q", text)
	}
}

// A bot Forgejo will not assign, such as one without write access, is logged
// once, and the start still lands.
func TestForgejoIssuesABotForgejoCannotAssignIsLoggedOnce(t *testing.T) {
	p := newTracking(t)
	p.server.Update(func() { p.app.CannotAssign = true })
	first, one := p.labelled("One", "alice", 1)
	second, two := p.labelled("Two", "alice", 2)
	for _, reference := range []string{one, two} {
		if err := p.tracker.Start(t.Context(), reference, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, issue := range []*fakeforgejo.Issue{first, second} {
		labels, _, comments, assignees := p.read(issue)
		if len(assignees) != 0 || !slices.Equal(labels, []string{trigger, inProgress}) || len(comments) != 1 {
			t.Fatalf("assignees = %q, labels = %q, comments = %+v", assignees, labels, comments)
		}
	}
	if got := strings.Count(p.log.String(), "cannot assign jidoka"); got != 1 {
		t.Fatalf("logged %d times:\n%s", got, p.log)
	}
}
