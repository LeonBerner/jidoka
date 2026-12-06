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
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	db := databasetest.Open(t)
	return New(db, runstore.New(db))
}

// q runs the SQL a test uses to set up or check a table directly.
func (s *Store) q() databasetest.Querier { return databasetest.SQL(s.db) }

func request(key string) NewJob {
	return NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice", SourceKey: key}
}

func createJob(t *testing.T, store *Store, key string) Job {
	t.Helper()
	job, created, err := store.CreateJob(t.Context(), request(key))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

func claimRun(t *testing.T, store *Store, job Job) *Claim {
	t.Helper()
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil)
	if err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	return claim
}

// endedAs is the end of a run that takes its job to state. A job cannot end a
// run cancelled: use moveTo, or jobs.Cancel.
func endedAs(state jobs.State) jobs.RunEnded {
	return endedAsPR(state, 0)
}

// endedAsPR is endedAs for a job whose run opened pull request number.
func endedAsPR(state jobs.State, number int) jobs.RunEnded {
	report := func(outcome string) *runnerv1.Report { return &runnerv1.Report{Outcome: outcome, Summary: "ended"} }
	switch state {
	case jobs.Working:
		return jobs.RunEnded{Status: runs.Interrupted, PR: prFor(number)}
	case jobs.Waiting:
		return jobs.RunEnded{Status: runs.Waiting, Gate: &jobs.Pause{Step: "approve"}, PR: prFor(number)}
	case jobs.PRReady:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomePRReady), PR: &jobs.PR{Number: number}}
	case jobs.Done:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeNoChange), PR: prFor(number)}
	case jobs.Failed:
		return jobs.RunEnded{Status: runs.Succeeded, Report: report(runnerv1.OutcomeFailed), PR: prFor(number)}
	}
	panic("a run cannot end a job " + string(state))
}

func prFor(number int) *jobs.PR {
	if number == 0 {
		return nil
	}
	return &jobs.PR{Number: number}
}

// runEnd is a run's end described by what it leaves its job: the state, and
// the pull request it opened, merged and had judged.
type runEnd struct {
	State                jobs.State
	PRNumber             int
	PROpenedAt, MergedAt *time.Time
	Reviews              *jobs.Reviews
	MergeGate            *jobs.MergeGate
	Shipping             string
	// Message is what a failed run says.
	Message string
}

func (e runEnd) ended() jobs.RunEnded {
	ended := endedAsPR(e.State, e.PRNumber)
	if pr := ended.PR; pr != nil {
		if e.PROpenedAt != nil {
			pr.OpenedAt = *e.PROpenedAt
		}
		if e.MergedAt != nil {
			pr.Merged, pr.ChangedAt = true, *e.MergedAt
			ended.Reviews = e.Reviews
		} else if e.State == jobs.Done {
			pr.Closed = true
		}
	}
	if e.Message != "" {
		ended.Report.Summary = e.Message
	}
	if e.MergeGate != nil || e.Shipping != "" {
		ended.Handover = &jobs.Handover{Watch: e.Shipping, MergeGate: e.MergeGate}
	}
	return ended
}

// dropReports forgets the report entries of a job, so a test that counts a
// job's entries counts the ones it added.
func dropReports(t *testing.T, store *Store, jobID string) {
	t.Helper()
	if _, err := store.q().ExecContext(t.Context(), `DELETE FROM job_entries WHERE job_id=? AND kind=?`, jobID, EntryReport); err != nil {
		t.Fatal(err)
	}
}

// failedWith is the end of a run that reported summary and failed.
func failedWith(summary string) jobs.RunEnded {
	return jobs.RunEnded{Status: runs.Succeeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: summary}}
}

// moveTo is the event that takes a working job to state.
func moveTo(state jobs.State) jobs.Event {
	if state == jobs.Cancelled {
		return jobs.Cancel{By: "test"}
	}
	return endedAs(state)
}

// reported is the status a runner reports to take its job to state: a
// cancelled turn is how a job goes on working.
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
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: runID, Status: reported(state)}, endedAs(state), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func reload(t *testing.T, store *Store, id string) Job {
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
	if err != nil || len(entries) != 1 || entries[0].Kind != EntryRequest || entries[0].Body != "Do the work" {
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
	if len(entries) != 2 || entries[1].Kind != EntryMessage || entries[1].PostedAt != nil {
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

func TestAddInputFollowsStateRows(t *testing.T) {
	for _, test := range []struct {
		from, want jobs.State
		kind       string
	}{
		{jobs.Working, jobs.Working, EntryComment},
		{jobs.PRReady, jobs.Working, EntryReview},
		{jobs.PRReady, jobs.Working, EntryCI},
		{jobs.PRReady, jobs.Working, EntryComment},
	} {
		store := openStore(t)
		job := createJob(t, store, "api:1")
		if _, _, err := store.Apply(t.Context(), job.ID, moveTo(test.from)); err != nil {
			t.Fatal(err)
		}
		got, added, err := store.AddInput(t.Context(), job.ID, Input{Kind: test.kind, Author: "bob", Body: "text", SourceKey: "k"})
		if err != nil || !added || got.State != test.want {
			t.Fatalf("%s + %s: state = %s, added = %v, err = %v", test.from, test.kind, got.State, added, err)
		}
		if _, added, err = store.AddInput(t.Context(), job.ID, Input{Kind: test.kind, Author: "bob", Body: "text", SourceKey: "k"}); err != nil || added {
			t.Fatalf("repeat added = %v, err = %v", added, err)
		}
	}
}

func TestAddInputScheduleContentionReturnsErrStillWorking(t *testing.T) {
	ctx := t.Context()
	store := openStore(t)

	firstReq := request("sched:nightly:1")
	firstReq.Source = "schedule:nightly"
	first, created, err := store.CreateJob(ctx, firstReq)
	if err != nil || !created {
		t.Fatalf("create first schedule job: created=%v err=%v", created, err)
	}
	if _, _, err := store.Apply(ctx, first.ID, endedAsPR(jobs.PRReady, 10)); err != nil {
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

	// Adding fresh input with a SourceKey to the pr_ready job must fail with
	// jobs.ErrStillWorking instead of silently returning (job, false, nil).
	_, added, err := store.AddInput(ctx, first.ID, Input{
		Kind:      EntryComment,
		Author:    "bob",
		Body:      "Please update the tests",
		SourceKey: "github:comment:fresh-1",
	})
	if !errors.Is(err, jobs.ErrStillWorking) || added {
		t.Fatalf("AddInput with fresh SourceKey during schedule contention: added=%v err=%v, want added=false err=jobs.ErrStillWorking", added, err)
	}
	if _, err := store.JobBySourceKey(ctx, "github:comment:fresh-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fresh SourceKey should not be recorded on contention: err=%v", err)
	}
	if got := reload(t, store, first.ID); got.State != jobs.PRReady {
		t.Fatalf("first job state = %s, want %s", got.State, jobs.PRReady)
	}
	entries, err := store.Entries(ctx, first.ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries after contended AddInput = %+v, err=%v", entries, err)
	}

	// Empty SourceKey must also return jobs.ErrStillWorking.
	if _, added, err := store.AddInput(ctx, first.ID, Input{
		Kind:   EntryComment,
		Author: "bob",
		Body:   "No source key",
	}); !errors.Is(err, jobs.ErrStillWorking) || added {
		t.Fatalf("AddInput without SourceKey during schedule contention: added=%v err=%v, want added=false err=jobs.ErrStillWorking", added, err)
	}

	// An already-recorded SourceKey remains idempotent even during contention.
	existing, added, err := store.AddInput(ctx, first.ID, Input{
		Kind:      EntryComment,
		Author:    "bob",
		Body:      "duplicate",
		SourceKey: "sched:nightly:1",
	})
	if err != nil || added || existing.ID != first.ID {
		t.Fatalf("duplicate SourceKey during contention: existing=%+v added=%v err=%v", existing, added, err)
	}

	// A working job on a different schedule does not block first.
	otherReq := request("sched:other:1")
	otherReq.Source = "schedule:other"
	if _, created, err := store.CreateJob(ctx, otherReq); err != nil || !created {
		t.Fatalf("create other schedule job: created=%v err=%v", created, err)
	}

	// Once the contending job on the same schedule leaves working, retrying
	// AddInput with the fresh SourceKey succeeds.
	if _, _, err := store.Apply(ctx, second.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	updated, added, err := store.AddInput(ctx, first.ID, Input{
		Kind:      EntryComment,
		Author:    "bob",
		Body:      "Please update the tests",
		SourceKey: "github:comment:fresh-1",
	})
	if err != nil || !added || updated.State != jobs.Working {
		t.Fatalf("AddInput after contention cleared: updated=%+v added=%v err=%v", updated, added, err)
	}
	if got, err := store.JobBySourceKey(ctx, "github:comment:fresh-1"); err != nil || got.ID != first.ID {
		t.Fatalf("JobBySourceKey = (%+v, %v), want %s", got, err, first.ID)
	}
}

func TestTurnsSinceHumanRestartsOnHumanInput(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	assertTurns := func(want int) {
		t.Helper()
		if got, err := store.TurnsSinceHuman(t.Context(), job.ID); err != nil || got != want {
			t.Fatalf("turns = %d, want %d, err = %v", got, want, err)
		}
	}
	assertTurns(0)
	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Working)
	assertTurns(1)
	claim = claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.PRReady)
	assertTurns(2)
	if _, _, err := store.AddInput(t.Context(), job.ID, Input{Kind: EntryComment, Author: "alice", Body: "Answer"}); err != nil {
		t.Fatal(err)
	}
	assertTurns(0)
	claim = claimRun(t, store, job)
	assertTurns(1)
	completeRun(t, store, claim.Run.ID, jobs.Working)
}

func TestOpenRestoresDataAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db, runstore.New(db))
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
	if run, err := New(reopenedDB, runstore.New(reopenedDB)).runs.Get(t.Context(), claim.Run.ID); err != nil || run.Status != runs.Running {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
}

func TestAnAutomationJobWithAPullRequestDoesNotHoldItsSchedule(t *testing.T) {
	store := openStore(t)
	scheduled := func(key string) NewJob {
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

func TestUnpostedMessagesOnlyIncludesIssueJobs(t *testing.T) {
	store := openStore(t)
	webJob := createJob(t, store, "run:web-1")
	if _, _, err := store.Apply(t.Context(), webJob.ID, jobs.RunEnded{Status: runs.Failed, Reason: "exit 1", PR: &jobs.PR{Number: 42}}); err != nil {
		t.Fatal(err)
	}
	// Even a legacy row with posted_at IS NULL on a non-issue job with a PR must not be posted.
	if _, err := store.q().ExecContext(t.Context(), `UPDATE job_entries SET posted_at=NULL WHERE job_id=? AND kind=?`, webJob.ID, EntryMessage); err != nil {
		t.Fatal(err)
	}

	issueReq := request("github:issue:9")
	issueReq.Source = "github"
	issueReq.IssueNumber = 9
	issueJob, _, err := store.CreateJob(t.Context(), issueReq)
	if err != nil {
		t.Fatal(err)
	}

	messages, err := store.UnpostedMessages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Number != 9 {
		t.Fatalf("messages = %+v, want only issue #9", messages)
	}
	if entries, err := store.Entries(t.Context(), issueJob.ID); err != nil || len(entries) < 2 {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
}

func TestJobHarnessModelRunsOnAndVarsRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	job, createdJob, err := store.CreateJob(ctx, NewJob{
		Source:    "schedule:audit-deps",
		Origin:    OriginSchedule,
		Repo:      "owner/api",
		Title:     "audit-deps",
		Body:      "Audit dependencies.",
		Agent:     "neon",
		Harness:   "codex",
		Model:     "gpt-5-codex",
		RunsOn:    []string{"GPU", "linux", "gpu"},
		Vars:      map[string]string{"environment": "staging", "notes": ""},
		CreatedBy: "alice",
		SourceKey: "schedule:audit-deps:manual:1",
	})
	if err != nil || !createdJob {
		t.Fatalf("create job = %+v, %v, %v", job, createdJob, err)
	}
	if job.Harness != "codex" || job.Model != "gpt-5-codex" || len(job.RunsOn) != 2 || job.RunsOn[0] != "gpu" || job.RunsOn[1] != "linux" || !maps.Equal(job.Vars, map[string]string{"environment": "staging", "notes": ""}) {
		t.Fatalf("job overrides = harness:%q model:%q runs_on:%v vars:%v", job.Harness, job.Model, job.RunsOn, job.Vars)
	}
	reloaded, err := store.Job(ctx, job.ID)
	if err != nil || reloaded.Harness != "codex" || reloaded.Model != "gpt-5-codex" || len(reloaded.RunsOn) != 2 || reloaded.RunsOn[0] != "gpu" || reloaded.RunsOn[1] != "linux" || !maps.Equal(reloaded.Vars, map[string]string{"environment": "staging", "notes": ""}) {
		t.Fatalf("reloaded job = %+v, %v", reloaded, err)
	}
}
