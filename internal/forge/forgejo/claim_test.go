package forgejo

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func (p *tracking) assignees(issue *fakeforgejo.Issue) []string {
	var found []string
	p.server.Read(func() { found = slices.Clone(issue.Assignees) })
	return found
}

// The start assigns the bot next to the issue's assignees. A rerun's start
// leaves them as they are, and the bot stays assigned after a failure and
// after the merge.
func TestForgejoIssuesStartAssignsTheBotNextToItsAssignees(t *testing.T) {
	p := newTracking(t)
	p.poll(t)
	issue, _ := p.labelled("Fix it", "alice", 1)
	p.server.Update(func() { issue.Assignees = []string{"alice"} })
	p.poll(t)
	job := p.jobs(t)[0]
	want := []string{"alice", "jidoka"}
	if got := p.assignees(issue); !slices.Equal(got, want) {
		t.Fatalf("assignees = %q, want %q", got, want)
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, jobs.CannotRun{Reason: "Tests failed"}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	// A person takes alice off while the job waits: the rerun claims nothing back but the bot.
	p.server.Update(func() { issue.Assignees = []string{"jidoka"} })
	if _, err := p.store.Rerun(t.Context(), job.ID, userID("alice")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.assignees(issue); !slices.Equal(got, []string{"jidoka"}) {
		t.Fatalf("assignees after the rerun = %q", got)
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.assignees(issue); !slices.Equal(got, []string{"jidoka"}) {
		t.Fatalf("assignees after the pull request = %q", got)
	}
}

// A bot Forgejo will not assign, such as one without write access, is logged
// once, and the start still lands.
func TestForgejoIssuesABotForgejoCannotAssignIsLoggedOnce(t *testing.T) {
	p := newTracking(t)
	p.tracker.options.Log = p.log
	p.server.Update(func() { p.app.CannotAssign = true })
	p.poll(t)
	first, _ := p.labelled("One", "alice", 1)
	second, _ := p.labelled("Two", "alice", 2)
	p.poll(t)
	if got := len(p.jobs(t)); got != 2 {
		t.Fatalf("jobs = %d", got)
	}
	for _, issue := range []*fakeforgejo.Issue{first, second} {
		labels, _, comments := p.read(issue)
		if len(p.assignees(issue)) != 0 || !slices.Equal(labels, []string{trigger, inProgress}) || len(comments) != 1 {
			t.Fatalf("assignees = %q, labels = %q, comments = %+v", p.assignees(issue), labels, comments)
		}
	}
	if got := strings.Count(p.log.String(), "cannot assign jidoka"); got != 1 {
		t.Fatalf("logged %d times:\n%s", got, p.log)
	}
}
