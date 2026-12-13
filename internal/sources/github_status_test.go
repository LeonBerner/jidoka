package sources

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// startGHIssue polls until one job is going on owner/repo#number, which alice
// labelled, and returns the job and the issue.
func (p *ghPolling) startGHIssue(t *testing.T, number int, change func(*fakeGHStoredIssue)) (jobstore.Job, *fakeGHStoredIssue) {
	t.Helper()
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	issue := p.fake.addIssue("owner/repo", number, "Title", "Body", "jidoka", "alice", p.now)
	if change != nil {
		change(issue)
	}
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	return listed[0], issue
}

func withStatus(name string) func(*fakeGHStoredIssue) {
	return func(issue *fakeGHStoredIssue) { issue.status = &name }
}

// The issue's status follows the job: In progress, In review, then Done.
func TestGitHubIssueStatusFollowsTheJobToDone(t *testing.T) {
	p := newGHPolling(t)
	job, issue := p.startGHIssue(t, 1, withStatus("Todo"))
	if got := p.fake.statusOf(issue); got != "In progress" {
		t.Fatalf("status after the start = %q", got)
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.fake.statusOf(issue); got != "In review" {
		t.Fatalf("status after the pull request = %q", got)
	}
	listed, err := p.store.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.store.SetPRState(t.Context(), listed, jobstore.PRUpdate{Number: 7, State: jobs.PRMerged, At: p.now}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.fake.statusOf(issue); got != "Done" || issue.state != "closed" {
		t.Fatalf("status after the merge = %q, state %q", got, issue.state)
	}
}

// A job that ends with no pull request, or fails, hands the issue back as Todo.
func TestGitHubIssueStatusGoesBackToTodo(t *testing.T) {
	for name, ended := range map[string]jobs.Event{
		"return": noChange("Nothing to change."),
		"fail":   jobs.CannotRun{Reason: "Tests failed"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newGHPolling(t)
			job, issue := p.startGHIssue(t, 1, withStatus("Backlog"))
			if _, _, err := p.store.Apply(t.Context(), job.ID, ended); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			if got := p.fake.statusOf(issue); got != "Todo" {
				t.Fatalf("status = %q", got)
			}
		})
	}
}

// Where statuses are off, the start writes none, and every milestone still lands.
func TestGitHubIssueStatusIsSkippedWhereItIsOff(t *testing.T) {
	p := newGHPolling(t)
	_, issue := p.startGHIssue(t, 1, nil)
	if p.fake.statusWrites != 0 || issue.status != nil {
		t.Fatalf("status writes = %d, status = %v", p.fake.statusWrites, issue.status)
	}
	if got := p.fake.issueComments("owner/repo", 1); len(got) != 1 {
		t.Fatalf("comments = %v", got)
	}
}

// A status GitHub ignores, because the caller may not set it, is logged once and
// fails no milestone.
func TestGitHubIssueStatusGitHubIgnoresIsLoggedOnce(t *testing.T) {
	p := newGHPolling(t)
	p.tracker.Log = p.log
	p.fake.refuseStatus = true
	job, issue := p.startGHIssue(t, 1, withStatus("Todo"))
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.fake.statusOf(issue); got != "Todo" {
		t.Fatalf("status = %q", got)
	}
	if got := p.fake.issueComments("owner/repo", 1); len(got) != 2 {
		t.Fatalf("comments = %v: want the start and the pull request", got)
	}
	if got := strings.Count(p.log.String(), "did not set the status"); got != 1 {
		t.Fatalf("logged %d times:\n%s", got, p.log)
	}
}

// With an account GitHub can assign, the start adds it next to the issue's
// assignees, and a rerun's start does not assign it again. It stays assigned
// after the job ends.
func TestGitHubIssueStartAssignsJidokaNextToItsAssignees(t *testing.T) {
	p := newGHPolling(t)
	p.tracker.Assignee = "jidoka-bot"
	p.fake.pushers = []string{"alice", "jidoka-bot"}
	job, issue := p.startGHIssue(t, 1, func(issue *fakeGHStoredIssue) { issue.assignees = []string{"alice"} })
	if want := []string{"alice", "jidoka-bot"}; !slices.Equal(issue.assignees, want) {
		t.Fatalf("assignees = %v, want %v", issue.assignees, want)
	}
	adds := p.fake.assigneeAdds
	if _, _, err := p.store.Apply(t.Context(), job.ID, jobs.CannotRun{Reason: "Tests failed"}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if _, err := p.store.Rerun(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if p.fake.assigneeAdds != adds {
		t.Fatalf("assignee adds = %d then %d: want the rerun to leave the claim", adds, p.fake.assigneeAdds)
	}
	if want := []string{"alice", "jidoka-bot"}; !slices.Equal(issue.assignees, want) {
		t.Fatalf("assignees after the rerun = %v, want %v", issue.assignees, want)
	}
}

// GitHub drops an assignee it cannot take, such as a GitHub App, without an
// error. That is logged once for the tracker, and the start still lands.
func TestGitHubIssueAnAssigneeGitHubDropsIsLoggedOnce(t *testing.T) {
	p := newGHPolling(t)
	p.tracker.Log = p.log
	p.tracker.Assignee = "jidoka-agent[bot]"
	p.fake.pushers = []string{"alice"}
	_, issue := p.startGHIssue(t, 1, nil)
	p.now = p.now.Add(time.Minute)
	p.fake.addIssue("owner/repo", 2, "Another", "Body", "jidoka", "alice", p.now)
	p.poll(t)
	if len(p.jobs(t)) != 2 || len(issue.assignees) != 0 {
		t.Fatalf("jobs = %d, assignees = %v", len(p.jobs(t)), issue.assignees)
	}
	for _, number := range []int{1, 2} {
		if got := p.fake.issueComments("owner/repo", number); len(got) != 1 {
			t.Fatalf("comments on #%d = %v: want the start", number, got)
		}
	}
	if got := strings.Count(p.log.String(), "cannot assign jidoka-agent[bot]"); got != 1 {
		t.Fatalf("logged %d times:\n%s", got, p.log)
	}
}

// With no account to claim with, as with a GitHub App, the start assigns no one.
func TestGitHubIssueStartWithNoAssigneeAssignsNoOne(t *testing.T) {
	p := newGHPolling(t)
	p.startGHIssue(t, 1, nil)
	if p.fake.assigneeAdds != 0 {
		t.Fatalf("assignee adds = %d", p.fake.assigneeAdds)
	}
}
