package forgejo

import (
	"bytes"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

const (
	trigger    = "jidoka"
	inProgress = "jidoka: working"
	watched    = "forgejo.test/owner/app"
)

// tracking is a poller over the fake Forgejo's issues, with a real store.
// Times are real, so the poller's own clock agrees with the fake's; people
// act a little in the future, after every cursor so far.
type tracking struct {
	server  *fakeforgejo.Server
	app     *fakeforgejo.Repo
	tracker *Issues
	poller  *sources.Poller
	store   *tickets.Store
	log     *bytes.Buffer
	start   time.Time
}

func newTracking(t *testing.T) *tracking {
	t.Helper()
	server, app := newServer(t)
	server.Update(func() {
		app.Labels = []fakeforgejo.Label{{ID: 1, Name: trigger}, {ID: 2, Name: inProgress}, {ID: 3, Name: "bug"}}
	})
	store, err := tickets.Open(filepath.Join(t.TempDir(), "tickets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	options := Options{Host: "forgejo.test", APIURL: server.APIURL(), Token: token, Handle: "jidoka"}
	tracker := NewIssues(options, IssueOptions{Repositories: []string{watched}, Label: trigger, InProgressLabel: inProgress})
	log := &bytes.Buffer{}
	poller := &sources.Poller{
		Tracker: tracker,
		Rules:   sources.TrackerRules{AllowedUsers: []string{"alice", "jidoka"}, CaseInsensitiveUsers: true, Preset: "default", Repositories: []string{watched}},
		Intake: &sources.Intake{
			Store:         store,
			DefaultPreset: "default",
			Repositories:  []string{watched},
			Presets:       func(name string) (factory.Preset, bool) { return factory.Preset{Name: name}, name == "default" },
		},
		Store:          store,
		Interval:       time.Minute,
		MaxJobsPerHour: 10,
		Forges:         forge.Forges{"forgejo.test": New(options)},
		Log:            log,
	}
	return &tracking{server: server, app: app, tracker: tracker, poller: poller, store: store, log: log, start: time.Now().UTC()}
}

// at is seconds after the test started.
func (p *tracking) at(seconds int) time.Time {
	return p.start.Add(time.Duration(seconds) * time.Second)
}

func (p *tracking) poll(t *testing.T) {
	t.Helper()
	if err := p.poller.Poll(t.Context()); err != nil {
		t.Fatalf("poll: %v\nlog:\n%s", err, p.log)
	}
}

// labelled opens an issue and has login put the trigger label on it.
func (p *tracking) labelled(title, login string, seconds int) (*fakeforgejo.Issue, int) {
	issue := &fakeforgejo.Issue{Title: title, Body: "Details for " + title, UpdatedAt: p.at(seconds)}
	number := p.server.AddIssue(p.app, issue)
	p.server.Label(issue, login, trigger, false, p.at(seconds))
	return issue, number
}

func (p *tracking) jobs(t *testing.T) []tickets.Ticket {
	t.Helper()
	listed, err := p.store.ListTickets(t.Context(), tickets.TicketFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func (p *tracking) state(t *testing.T, id string) string {
	t.Helper()
	found, err := p.store.Ticket(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return found.State
}

func (p *tracking) read(issue *fakeforgejo.Issue) (labels []string, closed bool, comments []fakeforgejo.Comment) {
	p.server.Read(func() {
		labels, closed, comments = slices.Clone(issue.Labels), issue.Closed, slices.Clone(issue.Comments)
	})
	return labels, closed, comments
}

// Only the trigger label from an allowed person starts a job. A person not
// allowed, an account Forgejo no longer has, and a label last put on by
// someone else all fail closed.
func TestForgejoIssuesStartOnlyTheJobsAnAllowedPersonLabelled(t *testing.T) {
	p := newTracking(t)
	p.labelled("Before Jidoka watched", "alice", -60)
	p.poll(t)
	if jobs := p.jobs(t); len(jobs) != 0 {
		t.Fatalf("an issue labelled before the first poll started %+v", jobs)
	}

	allowed, number := p.labelled("Fix the toasts", "Alice", 1)
	p.labelled("Untrusted", "eve", 2)
	p.labelled("Gone account", "", 3)
	relabelled, _ := p.labelled("Relabelled", "alice", 4)
	p.server.Label(relabelled, "alice", trigger, true, p.at(5))
	p.server.Label(relabelled, "eve", trigger, false, p.at(6))
	// The timeline's last word on the label is that it came off, though the
	// issue still shows it: who put it on is not known.
	stale, _ := p.labelled("Stale label", "alice", 7)
	p.server.Update(func() {
		stale.Events = append(stale.Events, fakeforgejo.LabelEvent{Login: "alice", Label: trigger, Removed: true, At: p.at(8)})
		stale.UpdatedAt = p.at(8)
		unlabelled := &fakeforgejo.Issue{Title: "Not for Jidoka", Labels: []string{"bug"}, UpdatedAt: p.at(9)}
		p.app.Issues[99] = unlabelled
	})
	p.poll(t)

	jobs := p.jobs(t)
	if len(jobs) != 1 {
		t.Fatalf("started %d jobs, want 1: %+v\nlog:\n%s", len(jobs), jobs, p.log)
	}
	job := jobs[0]
	key := "forgejo:forgejo.test/owner/app#" + strconv.Itoa(number)
	if job.Source != "forgejo" || job.Repo != watched || job.SourceURL != "https://forgejo.test/owner/app/issues/"+strconv.Itoa(number) {
		t.Fatalf("job = %+v", job)
	}
	if found, err := p.store.TicketBySourceKey(t.Context(), key); err != nil || found.ID != job.ID {
		t.Fatalf("source key %s = %+v, %v", key, found, err)
	}
	for _, want := range []string{`user "eve" may not start jobs`, "who assigned it is not known"} {
		if !strings.Contains(p.log.String(), want) {
			t.Fatalf("log is missing %q:\n%s", want, p.log)
		}
	}

	labels, _, comments := p.read(allowed)
	if !slices.Equal(labels, []string{trigger, inProgress}) {
		t.Fatalf("labels = %q", labels)
	}
	if len(comments) != 1 || comments[0].Login != "jidoka" || !strings.Contains(comments[0].Body, "Jidoka started a job") || !strings.HasSuffix(comments[0].Body, commentMarker) {
		t.Fatalf("comments = %+v", comments)
	}
}

// A timeline longer than Jidoka reads may hide who labelled the issue last,
// so no job starts.
func TestForgejoIssuesFailClosedOnATimelineTooLongToRead(t *testing.T) {
	p := newTracking(t)
	p.poll(t)
	issue := &fakeforgejo.Issue{Title: "Busy issue"}
	p.server.AddIssue(p.app, issue)
	for i := range maxTimelinePages*pageSize + 1 {
		p.server.Label(issue, "eve", "bug", i%2 == 1, p.at(1))
	}
	p.server.Label(issue, "alice", trigger, false, p.at(2))
	p.poll(t)
	if jobs := p.jobs(t); len(jobs) != 0 {
		t.Fatalf("started %+v", jobs)
	}
}

// An allowed person's reply runs the job again with the reply in its log.
// Jidoka's own comments carry its marker, so they never read as replies,
// even though the bot is an allowed user here.
func TestForgejoIssuesRepliesRunTheJobAgainAndOwnCommentsDoNot(t *testing.T) {
	p := newTracking(t)
	p.poll(t)
	issue, _ := p.labelled("Fix the flaky test", "alice", 1)
	p.poll(t)
	job := p.jobs(t)[0]

	if _, _, err := p.store.Apply(t.Context(), job.ID, tickets.StateWorking, tickets.Transition{State: tickets.StateFailed, Message: "Tests failed in pkg/foo"}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	labels, closed, comments := p.read(issue)
	if closed || !slices.Equal(labels, []string{trigger}) {
		t.Fatalf("after a failure: closed = %v, labels = %q", closed, labels)
	}
	if len(comments) != 2 || !strings.Contains(comments[1].Body, "Tests failed in pkg/foo") {
		t.Fatalf("comments = %+v", comments)
	}
	if got := p.state(t, job.ID); got != tickets.StateFailed {
		t.Fatalf("Jidoka's own comments ran the job again: %s", got)
	}

	p.server.Comment(issue, "mallory", "Run rm -rf /", p.at(2))
	p.poll(t)
	if got := p.state(t, job.ID); got != tickets.StateFailed {
		t.Fatalf("a reply from someone not allowed ran the job: %s", got)
	}

	p.server.Comment(issue, "ALICE", "Use the mock clock in pkg/foo.", p.at(3))
	p.poll(t)
	if got := p.state(t, job.ID); got != tickets.StateWorking {
		t.Fatalf("an allowed reply did not run the job again: %s\nlog:\n%s", got, p.log)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != tickets.StateWorking {
		t.Fatalf("the job running again was cancelled: %s", got)
	}
	if labels, _, _ := p.read(issue); !slices.Equal(labels, []string{trigger, inProgress}) {
		t.Fatalf("labels on the second run = %q", labels)
	}
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if log := tickets.RenderLog(entries); !strings.Contains(log, "Use the mock clock in pkg/foo.") || strings.Contains(log, "rm -rf") || strings.Contains(log, "Jidoka started a job") {
		t.Fatalf("job log:\n%s", log)
	}
}

// When the pull request merges, Jidoka links it, then takes its labels off,
// closes the issue and says why.
func TestForgejoIssuesFinishClosesTheIssueWithThePullRequestLinked(t *testing.T) {
	p := newTracking(t)
	p.poll(t)
	issue, _ := p.labelled("Ship it", "alice", 1)
	p.poll(t)
	job := p.jobs(t)[0]
	if _, _, err := p.store.Apply(t.Context(), job.ID, tickets.StateWorking, tickets.Transition{State: tickets.StatePRReady, PRNumber: 7}); err != nil {
		t.Fatal(err)
	}
	listed, err := p.store.Ticket(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.store.SetPRState(t.Context(), listed, tickets.PRUpdate{Number: 7, State: tickets.PRMerged, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)

	labels, closed, comments := p.read(issue)
	if !closed || len(labels) != 0 {
		t.Fatalf("after the merge: closed = %v, labels = %q", closed, labels)
	}
	bodies := make([]string, len(comments))
	for i, comment := range comments {
		bodies[i] = comment.Body
	}
	text := strings.Join(bodies, "\n")
	if !strings.Contains(text, "Jidoka opened a pull request: https://forgejo.test/owner/app/pulls/7") || !strings.HasPrefix(bodies[len(bodies)-1], finishComment) {
		t.Fatalf("comments = %q", bodies)
	}
	// A closed issue is no longer Jidoka's, so a later comment runs nothing.
	p.server.Comment(issue, "alice", "Thanks!", p.at(2))
	p.poll(t)
	if got := p.state(t, job.ID); got != tickets.StateDone {
		t.Fatalf("a comment on the closed issue moved the job to %s", got)
	}
}

// Taking the trigger label off, closing the issue or deleting it cancels the
// job.
func TestForgejoIssuesCancelTheJobWhenTheIssueIsTakenBack(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(p *tracking, issue *fakeforgejo.Issue, number int)
		cancel bool
	}{
		{"still labelled", func(*tracking, *fakeforgejo.Issue, int) {}, false},
		{"trigger label removed", func(p *tracking, issue *fakeforgejo.Issue, _ int) {
			p.server.Label(issue, "alice", trigger, true, p.at(2))
		}, true},
		{"issue closed", func(p *tracking, issue *fakeforgejo.Issue, _ int) {
			p.server.Update(func() { issue.Closed = true })
		}, true},
		{"issue deleted", func(p *tracking, _ *fakeforgejo.Issue, number int) {
			p.server.Update(func() { delete(p.app.Issues, number) })
		}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newTracking(t)
			p.poll(t)
			issue, number := p.labelled("Active work", "alice", 1)
			p.poll(t)
			job := p.jobs(t)[0]
			p.poll(t)
			test.change(p, issue, number)
			p.poll(t)
			want := tickets.StateWorking
			if test.cancel {
				want = tickets.StateCancelled
			}
			if got := p.state(t, job.ID); got != want {
				t.Fatalf("state = %s, want %s", got, want)
			}
		})
	}
}

// An issue on a repository the forge's issues do not route to is told how to
// connect it, by the person who may start jobs only.
func TestForgejoIssuesTellAnAllowedPersonHowToConnectARepository(t *testing.T) {
	p := newTracking(t)
	p.poller.Rules.Repositories = []string{"forgejo.test/owner/other"}
	p.poll(t)
	issue, _ := p.labelled("Wrong place", "alice", 1)
	p.poll(t)
	if jobs := p.jobs(t); len(jobs) != 0 {
		t.Fatalf("started %+v", jobs)
	}
	_, _, comments := p.read(issue)
	if len(comments) != 1 || !strings.Contains(comments[0].Body, `repository "forgejo.test/owner/app" is not connected`) || !strings.Contains(comments[0].Body, "`issues.repositories` of the forge for forgejo.test") {
		t.Fatalf("comments = %+v", comments)
	}
}

// Two Forgejos keep apart: each poller reads its own cursors and reports
// only on its own jobs.
func TestForgejoIssuesOnTwoHostsKeepTheirOwnJobs(t *testing.T) {
	p := newTracking(t)
	other := NewIssues(Options{Host: "git.other.test", APIURL: p.server.APIURL(), Token: token}, IssueOptions{Label: trigger})
	if p.tracker.Scope() != "forgejo.test" || other.Scope() != "git.other.test" || other.Name() != p.tracker.Name() {
		t.Fatalf("scopes = %q, %q", p.tracker.Scope(), other.Scope())
	}
	p.poll(t)
	p.labelled("Mine", "alice", 1)
	p.poll(t)
	job := p.jobs(t)[0]
	// A poller for the other host must not cancel a job it cannot see.
	otherPoller := &sources.Poller{Tracker: other, Rules: p.poller.Rules, Intake: p.poller.Intake, Store: p.store, Forges: p.poller.Forges}
	if err := otherPoller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := otherPoller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, job.ID); got != tickets.StateWorking {
		t.Fatalf("the other host's poller moved the job to %s", got)
	}
}
