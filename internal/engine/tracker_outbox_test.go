package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// call is one write a tracker was asked to make.
type call struct {
	method, issue, text, key string
}

// recordingTracker is a tracker that remembers its writes. fail makes the next writes fail.
type recordingTracker struct {
	tracker.Tracker
	name, scope string
	mu          sync.Mutex
	calls       []call
	fail        []error
}

func (r *recordingTracker) Name() string  { return r.name }
func (r *recordingTracker) Scope() string { return r.scope }

func (r *recordingTracker) write(method, issue, text, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.fail) > 0 {
		err := r.fail[0]
		r.fail = r.fail[1:]
		return err
	}
	r.calls = append(r.calls, call{method, issue, text, key})
	return nil
}

func (r *recordingTracker) Start(_ context.Context, issue, key string) error {
	return r.write("start", issue, "", key)
}
func (r *recordingTracker) Comment(_ context.Context, issue, body, key string) error {
	return r.write("comment", issue, body, key)
}
func (r *recordingTracker) Review(_ context.Context, issue, comment, key string) error {
	return r.write("review", issue, comment, key)
}
func (r *recordingTracker) Return(_ context.Context, issue, comment, key string) error {
	return r.write("return", issue, comment, key)
}
func (r *recordingTracker) Fail(_ context.Context, issue, reason, key string) error {
	return r.write("fail", issue, reason, key)
}
func (r *recordingTracker) Finish(_ context.Context, issue, key string) error {
	return r.write("finish", issue, "", key)
}

func (r *recordingTracker) made() []call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]call(nil), r.calls...)
}

// summary is the calls as "method issue", for comparing their order.
func summary(calls []call) []string {
	lines := make([]string, len(calls))
	for i, c := range calls {
		lines[i] = c.method + " " + c.issue
	}
	return lines
}

func withTrackers(e *Engine, trackers ...tracker.Tracker) {
	e.Trackers = func() []tracker.Tracker { return trackers }
	e.PublicURL = "https://jidoka.example.com"
}

// trackerJob is a job the way the poller starts one.
func trackerJob(t *testing.T, e *Engine, source, issue string) jobstore.Job {
	t.Helper()
	job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: source, Origin: source, Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: "default", CreatedBy: "alice", SourceKey: source + ":" + issue})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func apply(t *testing.T, e *Engine, job jobstore.Job, event jobs.Event) {
	t.Helper()
	if _, _, err := e.Store.Apply(t.Context(), job.ID, event); err != nil {
		t.Fatalf("%s: %v", event, err)
	}
}

func trackerRows(t *testing.T, e *Engine, jobID string) []jobstore.Delivery {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var kept []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverTracker {
			kept = append(kept, row)
		}
	}
	return kept
}

// Every milestone a job reaches is one call on its tracker, in the order it was reached.
func TestEveryMilestoneIsOneCallOnTheTracker(t *testing.T) {
	e := newEngine(t)
	fakeForge(e)
	linear := &recordingTracker{name: "linear"}
	withTrackers(e, linear)
	job := trackerJob(t, e, "linear", "issue-1")

	apply(t, e, job, jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve", Message: "Ship it?", Details: "SECRET", Timeout: time.Hour}})
	apply(t, e, job, jobs.GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_1"})
	apply(t, e, job, jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened"}, PR: &jobs.PR{Number: 42, OpenedAt: time.Now()}})
	deliver(t, e)

	calls := linear.made()
	if got, want := summary(calls), []string{"start issue-1", "comment issue-1", "review issue-1"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if gate := calls[1].text; !strings.Contains(gate, "Ship it?") || !strings.Contains(gate, "https://jidoka.example.com/#/jobs/"+job.ID) || strings.Contains(gate, "SECRET") {
		t.Fatalf("gate comment = %q", gate)
	}
	if want := "Jidoka opened a pull request: https://github.com/owner/repo/pull/42"; calls[2].text != want {
		t.Fatalf("pull request comment = %q, want %q", calls[2].text, want)
	}
	rows := trackerRows(t, e, job.ID)
	for i, row := range rows {
		if row.DeliveredAt == nil || calls[i].key != row.Key {
			t.Fatalf("row %d = %+v, call = %+v: want it delivered with its key sent", i, row, calls[i])
		}
	}

	// The merge, a rerun, and a failure.
	apply(t, e, job, jobs.PRSeen{Listed: reloaded(t, e, job).Generation(), Number: 42, State: jobs.PRMerged, At: time.Now()})
	apply(t, e, job, jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun})
	apply(t, e, job, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1"})
	deliver(t, e)
	more := linear.made()[3:]
	if got, want := summary(more), []string{"finish issue-1", "start issue-1", "fail issue-1"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if want := "The run ended without a report: exit 1"; more[2].text != want {
		t.Fatalf("failure reason = %q, want %q", more[2].text, want)
	}

	// A rerun that ends with no pull request hands the issue back with its result.
	apply(t, e, job, jobs.RunAgain{By: "ana", Touch: jobs.TouchReply})
	// A token in the result never reaches the issue, whoever can read it.
	const leaked = "ghp_0123456789abcdefABCDEF0123456789abcd"
	apply(t, e, job, jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Nothing to change. Used " + leaked}})
	deliver(t, e)
	last := linear.made()[6:]
	if got, want := summary(last), []string{"start issue-1", "return issue-1"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if !strings.Contains(last[1].text, "Nothing to change. Used ***") || strings.Contains(last[1].text, leaked) || !strings.Contains(last[1].text, "Reply here") {
		t.Fatalf("result = %q", last[1].text)
	}
}

func reloaded(t *testing.T, e *Engine, job jobstore.Job) jobstore.Job {
	t.Helper()
	got, err := e.Store.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAClosedPullRequestIsToldWithItsLink(t *testing.T) {
	e := newEngine(t)
	fakeForge(e)
	linear := &recordingTracker{name: "linear"}
	withTrackers(e, linear)
	job := trackerJob(t, e, "linear", "issue-2")
	apply(t, e, job, jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened"}, PR: &jobs.PR{Number: 9, OpenedAt: time.Now()}})
	apply(t, e, job, jobs.PRSeen{Listed: reloaded(t, e, job).Generation(), Number: 9, State: jobs.PRClosed, At: time.Now()})
	deliver(t, e)
	calls := linear.made()
	if len(calls) != 3 || calls[2].text != "Jidoka's pull request was closed without merging: https://github.com/owner/repo/pull/9" {
		t.Fatalf("calls = %+v", calls)
	}
}

// The tracker of a job is the one with its source's name whose scope its issue starts with.
func TestAMessageGoesToTheTrackerWithItsSourceAndScope(t *testing.T) {
	e := newEngine(t)
	linear := &recordingTracker{name: "linear"}
	one := &recordingTracker{name: "forgejo", scope: "git.one"}
	two := &recordingTracker{name: "forgejo", scope: "git.two"}
	withTrackers(e, linear, one, two)
	trackerJob(t, e, "forgejo", "git.two/owner/app#4")
	deliver(t, e)
	if len(linear.made()) != 0 || len(one.made()) != 0 || len(two.made()) != 1 || two.made()[0].issue != "git.two/owner/app#4" {
		t.Fatalf("linear = %+v, one = %+v, two = %+v", linear.made(), one.made(), two.made())
	}
}

// No sender is registered while no tracker is configured, so the rows are not claimed and
// wait untouched. A tracker that is configured later gets them at once.
func TestTrackerRowsWaitWhileNoTrackerIsConfigured(t *testing.T) {
	e := newEngine(t)
	job := trackerJob(t, e, "linear", "issue-3")
	deliver(t, e)
	if row := trackerRows(t, e, job.ID)[0]; row.DeliveredAt != nil || row.Attempts != 0 || row.LastError != "" {
		t.Fatalf("row = %+v, want it untouched", row)
	}
	linear := &recordingTracker{name: "linear"}
	withTrackers(e, linear)
	deliver(t, e)
	if got := linear.made(); len(got) != 1 || got[0].method != "start" {
		t.Fatalf("calls = %+v", got)
	}
}

// A row whose tracker is not configured while others are fails with the reason on it, and
// is sent after its backoff once the tracker is configured.
func TestARowForATrackerThatIsNotConfiguredWaitsWithItsReason(t *testing.T) {
	e := newEngine(t)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	forgejo := &recordingTracker{name: "forgejo", scope: "git.one"}
	withTrackers(e, forgejo)
	job := trackerJob(t, e, "linear", "issue-4")
	deliver(t, e)
	row := trackerRows(t, e, job.ID)[0]
	if row.DeliveredAt != nil || row.Attempts != 1 || !strings.Contains(row.LastError, "no linear tracker is configured") {
		t.Fatalf("row = %+v", row)
	}
	linear := &recordingTracker{name: "linear"}
	withTrackers(e, forgejo, linear)
	now = now.Add(retryAfter(1) + time.Second)
	deliver(t, e)
	if got := linear.made(); len(got) != 1 {
		t.Fatalf("calls = %+v", got)
	}
}

// A job that merged is never moved back to In Progress by a start that was late: the rows of a
// job are sent in order, so the merge waits for the start.
func TestAJobsMilestonesAreToldInOrderEvenWhenOneFails(t *testing.T) {
	e := newEngine(t)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	linear := &recordingTracker{name: "linear", fail: []error{errors.New("linear is down")}}
	withTrackers(e, linear)
	fakeForge(e)
	job := trackerJob(t, e, "linear", "issue-5")
	apply(t, e, job, jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Merged it."}, PR: &jobs.PR{Number: 7, Merged: true, OpenedAt: now, ChangedAt: now}})

	deliver(t, e)
	if got := linear.made(); len(got) != 0 {
		t.Fatalf("calls = %+v, want none while the start fails", got)
	}
	rows := trackerRows(t, e, job.ID)
	if rows[0].Attempts != 1 || !strings.Contains(rows[0].LastError, "linear is down") || rows[1].Attempts != 0 {
		t.Fatalf("rows = %+v", rows)
	}

	now = now.Add(retryAfter(1) + time.Second)
	deliver(t, e)
	if got, want := summary(linear.made()), []string{"start issue-5", "comment issue-5", "finish issue-5"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestAJobThatDidNotComeFromATrackerIsNeverToldToOne(t *testing.T) {
	e := newEngine(t)
	linear := &recordingTracker{name: "linear"}
	withTrackers(e, linear)
	job := newJob(t, e, "api")
	apply(t, e, job, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1"})
	deliver(t, e)
	if got := linear.made(); len(got) != 0 {
		t.Fatalf("calls = %+v", got)
	}
}
