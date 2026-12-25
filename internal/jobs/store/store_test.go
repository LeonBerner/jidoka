package jobstore

import (
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	db := databasetest.Open(t)
	return New(db)
}

func (s *Store) q() databasetest.Querier { return databasetest.SQL(s.db) }

func request(key string) record.NewJob {
	return record.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice", SourceKey: key}
}

func createJob(t *testing.T, store *Store, key string) record.Job {
	t.Helper()
	job, created, err := store.CreateJob(t.Context(), request(key))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

func claimRun(t *testing.T, store *Store, job record.Job) *record.Claim {
	t.Helper()
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	return claim
}

func dropReports(t *testing.T, store *Store, jobID string) {
	t.Helper()
	if _, err := store.q().ExecContext(t.Context(), `DELETE FROM job_entries WHERE job_id=? AND kind=?`, jobID, record.EntryReport); err != nil {
		t.Fatal(err)
	}
}

func failedWith(summary string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Succeeded, Ending: jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: summary}}}
}

func moveTo(state jobs.State) jobs.Event {
	if state == jobs.Cancelled {
		return jobs.Cancel{By: "test"}
	}
	return jobstest.EndedAs(state)
}

// A cancelled turn is how a job goes on working.
func reported(state jobs.State) runs.State {
	switch state {
	case jobs.Working:
		return runs.Cancelled
	case jobs.Waiting:
		return runs.Waiting
	}
	return runs.Succeeded
}

func completeRun(t *testing.T, store *Store, runID string, state jobs.State) {
	t.Helper()
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: runID, Status: reported(state)}, jobstest.EndedAs(state).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func reload(t *testing.T, store *Store, id string) record.Job {
	t.Helper()
	job, err := store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestCreateJobHasIDBranchAndFirstEntry(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	if len(job.ID) != 18 || !strings.HasPrefix(job.ID, "j_") || job.State != jobs.Working || job.Branch() != "jidoka/"+job.ID {
		t.Fatalf("job = %+v", job)
	}
	entries, err := store.Entries(t.Context(), job.ID)
	if err != nil || len(entries) != 1 || entries[0].Kind != record.EntryRequest || entries[0].Body != "Do the work" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
}

func TestCreateJobIsIdempotentBySourceKey(t *testing.T) {
	store := openStore(t)
	first := createJob(t, store, "github:comment:1")
	second, created, err := store.CreateJob(t.Context(), request("github:comment:1"))
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("second = %+v, created = %v, err = %v", second, created, err)
	}
}

func TestOneActiveJobPerIssueAndAcknowledgement(t *testing.T) {
	store := openStore(t)
	withIssue := request("api:1")
	withIssue.IssueNumber = 7
	first, created, err := store.CreateJob(t.Context(), withIssue)
	if err != nil || !created {
		t.Fatal(err)
	}
	entries, _ := store.Entries(t.Context(), first.ID)
	if len(entries) != 2 || entries[1].Kind != record.EntryMessage {
		t.Fatalf("no acknowledgement: %+v", entries)
	}
	withIssue.SourceKey = "api:2"
	second, created, err := store.CreateJob(t.Context(), withIssue)
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("second job for an active issue: %+v, %v", second, err)
	}
	if _, err = store.Cancel(t.Context(), first.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	withIssue.SourceKey = "api:3"
	third, created, err := store.CreateJob(t.Context(), withIssue)
	if err != nil || !created || third.ID == first.ID {
		t.Fatalf("ended job blocked a new one: %+v, %v", third, err)
	}
}

func TestAReplyMovesAJobAsItsStateSays(t *testing.T) {
	for _, from := range []jobs.State{jobs.Working, jobs.PRReady, jobs.Done, jobs.Failed} {
		store := openStore(t)
		job := createJob(t, store, "api:1")
		if from != jobs.Working {
			if _, _, err := store.apply(t.Context(), job.ID, moveTo(from)); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "text", Key: "k"}})
		if err != nil || got.State != jobs.Working || got.Replied != (from == jobs.Working) {
			t.Fatalf("a reply to a %s job = (%+v, %v), want working, with the reply waiting only for a run going", from, got, err)
		}
		if commented, err := store.JobBySourceKey(t.Context(), "k"); err != nil || commented.ID != job.ID {
			t.Fatalf("%s: the reply's key names %+v, err = %v", from, commented, err)
		}
	}
}

func TestAReplyDuringScheduleContentionReturnsErrStillWorking(t *testing.T) {
	ctx := t.Context()
	store := openStore(t)

	firstReq := request("sched:nightly:1")
	firstReq.Source = "schedule:nightly"
	first, created, err := store.CreateJob(ctx, firstReq)
	if err != nil || !created {
		t.Fatalf("create first schedule job: created=%v err=%v", created, err)
	}
	if _, _, err := store.apply(ctx, first.ID, jobstest.EndedAsPR(jobs.PRReady, 10)); err != nil {
		t.Fatal(err)
	}
	dropReports(t, store, first.ID)

	// A second job for the same schedule can legitimately start working while
	// the earlier job is in pr_ready.
	secondReq := request("sched:nightly:2")
	secondReq.Source = "schedule:nightly"
	second, created, err := store.CreateJob(ctx, secondReq)
	if err != nil || !created || second.ID == first.ID {
		t.Fatalf("create second schedule job: second=%+v created=%v err=%v", second, created, err)
	}

	if _, err := store.Reply(ctx, first.ID, "bob", "", []jobs.Comment{{Body: "Please update the tests"}}); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("Reply during schedule contention: err=%v, want jobs.ErrStillWorking", err)
	}
	if got := reload(t, store, first.ID); got.State != jobs.PRReady || got.Replied {
		t.Fatalf("first job = %+v, want %s with no reply waiting", got, jobs.PRReady)
	}
	entries, err := store.Entries(ctx, first.ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries after a refused reply = %+v, err=%v", entries, err)
	}

	otherReq := request("sched:other:1")
	otherReq.Source = "schedule:other"
	if _, created, err := store.CreateJob(ctx, otherReq); err != nil || !created {
		t.Fatalf("create other schedule job: created=%v err=%v", created, err)
	}

	if _, _, err := store.apply(ctx, second.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	updated, err := store.Reply(ctx, first.ID, "bob", "", []jobs.Comment{{Body: "Please update the tests"}})
	if err != nil || updated.State != jobs.Working {
		t.Fatalf("Reply after contention cleared: updated=%+v err=%v", updated, err)
	}
}

func TestAJobKeepsItsRetriesUntilAPersonReplies(t *testing.T) {
	store := openStore(t)
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	lost := jobs.RunEnded{Ending: jobs.Ending{Retry: jobs.RetryPolicies{jobs.RunnerLost: {Retries: 2, Backoff: 10 * time.Second}}}}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, lost.Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	retrying, err := store.Job(t.Context(), job.ID)
	if retryAt := now.Add(10 * time.Second); err != nil || retrying.Retried != (jobs.Retries{jobs.RunnerLost: 1}) || retrying.RetryAt == nil || !retrying.RetryAt.Equal(retryAt) {
		t.Fatalf("job = %+v, err = %v; want one retry after a lost runner, at %s", retrying, err, retryAt)
	}
	answered, err := store.Reply(t.Context(), job.ID, "alice", "", []jobs.Comment{{Body: "Answer"}})
	if err != nil || answered.Retried != (jobs.Retries{}) || answered.RetryAt != nil {
		t.Fatalf("job = %+v, err = %v; want no retries and no wait", answered, err)
	}
}

func TestOpenRestoresDataAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedDB, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedDB.Close()
	if run, err := New(reopenedDB).Run(t.Context(), claim.Run.ID); err != nil || run.Status != runs.Running {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
}

func TestAnAutomationJobWithAPullRequestDoesNotHoldItsSchedule(t *testing.T) {
	store := openStore(t)
	scheduled := func(key string) record.NewJob {
		job := request(key)
		job.Source = "schedule:nightly"
		return job
	}
	first, created, err := store.CreateJob(t.Context(), scheduled("schedule:nightly:1"))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if again, created, err := store.CreateJob(t.Context(), scheduled("schedule:nightly:2")); err != nil || created || again.ID != first.ID {
		t.Fatalf("a second job started while the first works: %+v, %v, %v", again, created, err)
	}
	completeRun(t, store, claimRun(t, store, first).Run.ID, jobs.PRReady)
	if next, created, err := store.CreateJob(t.Context(), scheduled("schedule:nightly:3")); err != nil || !created || next.ID == first.ID {
		t.Fatalf("next = %+v, created = %v, err = %v", next, created, err)
	}
}

func TestJobOverrideRunsOnAndVarsRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	override := contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "high", Advisor: "opus"}
	job, createdJob, err := store.CreateJob(ctx, record.NewJob{
		Source:       "schedule:audit-deps",
		Origin:       record.OriginSchedule,
		Repo:         "owner/api",
		Title:        "audit-deps",
		Body:         "Audit dependencies.",
		Agent:        "neon",
		AgentOptions: override,
		RunsOn:       []string{"GPU", "linux", "gpu"},
		Vars:         map[string]string{"environment": "staging", "notes": ""},
		CreatedBy:    "alice",
		SourceKey:    "schedule:audit-deps:manual:1",
	})
	if err != nil || !createdJob {
		t.Fatalf("create job = %+v, %v, %v", job, createdJob, err)
	}
	if job.AgentOptions != override || len(job.RunsOn) != 2 || job.RunsOn[0] != "gpu" || job.RunsOn[1] != "linux" || !maps.Equal(job.Vars, map[string]string{"environment": "staging", "notes": ""}) {
		t.Fatalf("job overrides = %+v runs_on:%v vars:%v", job.AgentOptions, job.RunsOn, job.Vars)
	}
	reloaded, err := store.Job(ctx, job.ID)
	if err != nil || reloaded.AgentOptions != override || len(reloaded.RunsOn) != 2 || reloaded.RunsOn[0] != "gpu" || reloaded.RunsOn[1] != "linux" || !maps.Equal(reloaded.Vars, map[string]string{"environment": "staging", "notes": ""}) {
		t.Fatalf("reloaded job = %+v, %v", reloaded, err)
	}
	if _, err := store.q().ExecContext(ctx, `UPDATE jobs SET agent_options = '{"effort":' WHERE id = ?`, job.ID); err != nil {
		t.Fatal(err)
	}
	if damaged, err := store.Job(ctx, job.ID); err == nil || !strings.Contains(err.Error(), "decode the agent options") {
		t.Fatalf("a job with damaged options = %+v, %v", damaged, err)
	}
}
