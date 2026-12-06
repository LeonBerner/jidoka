package jobstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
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

func TestOneActiveAgentRunPerJob(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil); err == nil {
		t.Fatal("second active agent run accepted")
	}
}

func TestClaimRunGivesOldestMatchingHarnessAndConsumesInput(t *testing.T) {
	store := openStore(t)
	first := createJob(t, store, "api:1")
	second := createJob(t, store, "api:2")
	if _, err := store.QueueRun(t.Context(), first.ID, "codex", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), second.ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil)
	if err != nil || claim == nil || claim.Job.ID != second.ID || claim.Run.Runner != "runner-1" || claim.Run.Status != runs.Running {
		t.Fatalf("claim = %+v, err = %v", claim, err)
	}
	if claim.Entries[0].ConsumedByRun != claim.Run.ID {
		t.Fatalf("input not consumed: %+v", claim.Entries[0])
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now(), nil); err != nil || none != nil {
		t.Fatalf("none = %v, err = %v", none, err)
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", nil, time.Now(), nil); err != nil || none != nil {
		t.Fatalf("empty harness list: %v, %v", none, err)
	}
}

func TestCompleteRunAppliesTransitionAndStoresResult(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	tokens, cost := int64(12), 0.5
	report := &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Stuck"}
	_, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Report: report, Tokens: &tokens, Cost: &cost}, jobs.RunEnded{Report: report}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s", got.State)
	}
	run, _ := store.runs.Get(t.Context(), claim.Run.ID)
	if run.Status != runs.Succeeded || *run.Tokens != 12 || *run.Cost != 0.5 || run.Report.Summary != "Stuck" || run.EndedAt == nil {
		t.Fatalf("run = %+v", run)
	}
	entries, _ := store.Entries(t.Context(), job.ID)
	if entries[1].Kind != EntryReport || entries[2].Kind != EntryMessage || entries[2].Body != "Stuck" {
		t.Fatalf("entries = %+v", entries)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, endedAs(jobs.Done), nil, nil); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("second completion: %v", err)
	}
}

func TestCompleteRunKeepsTheSavedPatch(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, err := store.runs.Patch(t.Context(), claim.Run.ID); !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("patch before completion: %v", err)
	}
	patch := []byte("Subject: [PATCH] Use Postgres\n\x00binary")
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Failed, Patch: patch}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	if body, err := store.runs.Patch(t.Context(), claim.Run.ID); err != nil || string(body) != string(patch) {
		t.Fatalf("patch = %q, %v", body, err)
	}
	runs, err := store.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 1 || !runs[0].Patch {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
}

func TestARunWithoutAPatchSaysSo(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Failed}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	if run, err := store.runs.Get(t.Context(), claim.Run.ID); err != nil || run.Patch {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	if _, err := store.runs.Patch(t.Context(), claim.Run.ID); !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("patch: %v", err)
	}
}

func TestCompleteRunStoresStagesInOrder(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	tokens, cost := int64(12), 0.5
	stages := []runnerv1.StageResult{
		{Name: "build", Kind: "agent", State: "succeeded", Outcome: runnerv1.OutcomePRReady, Tokens: &tokens, Cost: &cost, DurationMillis: 1500},
		{Name: "test", Kind: "script", State: "failed", DurationMillis: 20, Error: "command exited with status 1"},
		{Name: "review", Kind: "agent", State: runnerv1.StageSkipped, Tokens: &tokens, CostUnknown: true},
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Failed, Stages: stages}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	runs, err := store.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 1 || len(runs[0].Stages) != 3 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	build, test, review := runs[0].Stages[0], runs[0].Stages[1], runs[0].Stages[2]
	if build.Name != "build" || build.Outcome != runnerv1.OutcomePRReady || *build.Tokens != 12 || *build.Cost != 0.5 || build.DurationMillis != 1500 {
		t.Fatalf("build = %+v", build)
	}
	if test.Kind != "script" || test.State != "failed" || test.Tokens != nil || test.Cost != nil || test.Error != "command exited with status 1" {
		t.Fatalf("test = %+v", test)
	}
	if review.State != runnerv1.StageSkipped || review.Cost != nil || !review.CostUnknown || build.CostUnknown {
		t.Fatalf("review = %+v", review)
	}
}

func TestWaitingInputReturnsJobToWorking(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, _, err := store.AddInput(t.Context(), job.ID, Input{Kind: EntryComment, Author: "bob", Body: "Also this", SourceKey: "github:comment:2"}); err != nil {
		t.Fatal(err)
	}
	completeRun(t, store, claim.Run.ID, jobs.PRReady)
	if got := reload(t, store, job.ID); got.State != jobs.Working {
		t.Fatalf("state = %s", got.State)
	}
}

func TestAFailedRunIgnoresWaitingInput(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, _, err := store.AddInput(t.Context(), job.ID, Input{Kind: EntryCI, Author: "github", Body: "CI failed on abc", SourceKey: "github:ci:abc"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s", got.State)
	}
}

func TestEndedJobIgnoresWaitingInputAndCompletion(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	_, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, endedAs(jobs.Done), nil, nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Cancelled {
		t.Fatalf("state = %s", got.State)
	}
	if run, _ := store.runs.Get(t.Context(), claim.Run.ID); run.Status != runs.Cancelled {
		t.Fatalf("status = %s", run.Status)
	}
	if _, added, err := store.AddInput(t.Context(), job.ID, Input{Kind: EntryComment, Author: "bob", Body: "late"}); err != nil || added {
		t.Fatalf("added = %v, err = %v", added, err)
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

func TestLeasesRenewExpireAndAskRunnersToStop(t *testing.T) {
	store := openStore(t)
	now := time.Now()
	store.SetClock(func() time.Time { return now })
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if cancel, err := store.RenewLease(t.Context(), claim.Run.ID, now.Add(10*time.Minute)); err != nil || cancel {
		t.Fatalf("cancel = %v, err = %v", cancel, err)
	}
	now = now.Add(9 * time.Minute)
	if count, err := store.runs.ExpireLeases(t.Context()); err != nil || count != 0 {
		t.Fatalf("count = %d, err = %v", count, err)
	}
	now = now.Add(2 * time.Minute)
	if count, err := store.runs.ExpireLeases(t.Context()); err != nil || count != 1 {
		t.Fatalf("count = %d, err = %v", count, err)
	}
	if run, _ := store.runs.Get(t.Context(), claim.Run.ID); run.Status != runs.Interrupted {
		t.Fatalf("status = %s", run.Status)
	}
	if _, err := store.RenewLease(t.Context(), claim.Run.ID, now); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("expired run renewed: %v", err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, endedAs(jobs.Done), nil, nil); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("expired run completed: %v", err)
	}
	if _, err := store.RenewLease(t.Context(), "run_unknown", now); !errors.Is(err, runstore.ErrNotFound) {
		t.Fatalf("unknown run: %v", err)
	}
}

func TestHeartbeatTellsRunnerToStopAfterCancel(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if cancel, err := store.RenewLease(t.Context(), claim.Run.ID, time.Now().Add(time.Minute)); err != nil || !cancel {
		t.Fatalf("cancel = %v, err = %v", cancel, err)
	}
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); !errors.Is(err, jobs.ErrEnded) {
		t.Fatalf("second cancel: %v", err)
	}
}

func TestCancelStopsQueuedRun(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	run, err := store.QueueRun(t.Context(), job.ID, "claude", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.runs.Get(t.Context(), run.ID); got.Status != runs.Cancelled {
		t.Fatalf("status = %s", got.Status)
	}
	if claim, _ := store.ClaimRun(context.Background(), "r", []string{"claude"}, time.Now(), nil); claim != nil {
		t.Fatal("cancelled run was claimed")
	}
}

func TestQueueRunRefusesAJobThatIsNotWorking(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil); !errors.Is(err, jobs.ErrNotWorking) {
		t.Fatalf("err = %v", err)
	}
	if claim, _ := store.ClaimRun(t.Context(), "r", []string{"claude"}, time.Now(), nil); claim != nil {
		t.Fatal("a cancelled job got a run")
	}
}

func TestJobsAwaitingRunSkipsActiveRunsAndOtherStates(t *testing.T) {
	store := openStore(t)
	waiting := createJob(t, store, "api:1")
	busy := createJob(t, store, "api:2")
	paused := createJob(t, store, "api:3")
	if _, err := store.QueueRun(t.Context(), busy.ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply(t.Context(), paused.ID, moveTo(jobs.PRReady)); err != nil {
		t.Fatal(err)
	}
	awaiting, err := store.JobsAwaitingRun(t.Context())
	if err != nil || len(awaiting) != 1 || awaiting[0].ID != waiting.ID {
		t.Fatalf("jobs = %+v, err = %v", awaiting, err)
	}
}

func event(sequence int, kind string) json.RawMessage {
	body, _ := json.Marshal(runnerv1.RunEvent{Sequence: int64(sequence), Type: kind})
	return body
}

func TestIngestRunEventsIsOrderedAndIdempotent(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	id := claim.Run.ID
	if cursor, err := store.runs.IngestEvents(t.Context(), id, []json.RawMessage{event(1, "a"), event(2, "b")}); err != nil || cursor != 2 {
		t.Fatalf("cursor = %d, err = %v", cursor, err)
	}
	if cursor, err := store.runs.IngestEvents(t.Context(), id, []json.RawMessage{event(2, "b"), event(3, "c")}); err != nil || cursor != 3 {
		t.Fatalf("replay cursor = %d, err = %v", cursor, err)
	}
	if _, err := store.runs.IngestEvents(t.Context(), id, []json.RawMessage{event(5, "e")}); err == nil {
		t.Fatal("gap accepted")
	}
	if _, err := store.runs.IngestEvents(t.Context(), id, []json.RawMessage{event(1, "different")}); err == nil {
		t.Fatal("conflict accepted")
	}
	page, err := store.runs.Events(t.Context(), id, 1)
	if err != nil || page.Cursor != 3 || len(page.Events) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	completeRun(t, store, id, jobs.Done)
	if _, err := store.runs.IngestEvents(t.Context(), id, []json.RawMessage{event(4, "d")}); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("ended run accepted events: %v", err)
	}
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

func TestListJobsLimitsToTheNewest(t *testing.T) {
	store := openStore(t)
	for index := range maxListedJobs + 2 {
		createJob(t, store, fmt.Sprintf("api:%d", index))
	}
	listed, err := store.ListJobs(t.Context(), JobFilter{})
	if err != nil || len(listed) != maxListedJobs {
		t.Fatalf("count = %d, err = %v", len(listed), err)
	}
}

func TestListJobsPutsANewerFinishedJobFirst(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return start })
	active := createJob(t, store, "api:active")
	store.SetClock(func() time.Time { return start.Add(time.Minute) })
	finished := createJob(t, store, "api:finished")
	if _, err := store.Cancel(t.Context(), finished.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListJobs(t.Context(), JobFilter{})
	if err != nil || len(listed) != 2 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	if listed[0].ID != finished.ID || listed[1].ID != active.ID {
		t.Fatalf("order = %s, %s, want %s first", listed[0].ID, listed[1].ID, finished.ID)
	}
}

func TestListJobsPagePaginatesBeyondDefaultLimit(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const totalJobs = maxListedJobs + 15
	createdIDs := make([]string, 0, totalJobs)
	for index := range totalJobs {
		at := start.Add(time.Duration(index) * time.Second)
		store.SetClock(func() time.Time { return at })
		job := createJob(t, store, fmt.Sprintf("api:%d", index))
		createdIDs = append(createdIDs, job.ID)
	}

	// Default call stays backward compatible at 200 jobs while reporting total and has_more.
	firstDefault, err := store.ListJobsPage(t.Context(), JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(firstDefault.Jobs) != DefaultJobLimit || firstDefault.Total != totalJobs || firstDefault.Limit != DefaultJobLimit || firstDefault.Offset != 0 || !firstDefault.HasMore {
		t.Fatalf("default page = len=%d total=%d limit=%d offset=%d has_more=%v", len(firstDefault.Jobs), firstDefault.Total, firstDefault.Limit, firstDefault.Offset, firstDefault.HasMore)
	}

	// Walk every job 50 at a time and verify we reach past the 200-job mark cleanly.
	seen := make([]string, 0, totalJobs)
	for offset := 0; offset < totalJobs; offset += 50 {
		page, err := store.ListJobsPage(t.Context(), JobFilter{Limit: 50, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		wantHasMore := offset+len(page.Jobs) < totalJobs
		if page.Total != totalJobs || page.Offset != offset || page.Limit != 50 || page.HasMore != wantHasMore {
			t.Fatalf("offset %d: total=%d limit=%d offset=%d has_more=%v (want %v)", offset, page.Total, page.Limit, page.Offset, page.HasMore, wantHasMore)
		}
		for _, job := range page.Jobs {
			seen = append(seen, job.ID)
		}
	}
	if len(seen) != totalJobs {
		t.Fatalf("seen = %d, want %d", len(seen), totalJobs)
	}
	// Newest created first.
	for i := range totalJobs {
		want := createdIDs[totalJobs-1-i]
		if seen[i] != want {
			t.Fatalf("position %d = %s, want %s", i, seen[i], want)
		}
	}

	// Past the end returns an empty slice, not nil.
	empty, err := store.ListJobsPage(t.Context(), JobFilter{Limit: 50, Offset: totalJobs + 10})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Jobs == nil || len(empty.Jobs) != 0 || empty.HasMore || empty.Total != totalJobs {
		t.Fatalf("empty page = %+v", empty)
	}
}

func TestListJobsPageFiltersStatesCountsAndSources(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	step := 0
	nextTime := func() time.Time {
		step++
		return start.Add(time.Duration(step) * time.Minute)
	}
	store.SetClock(nextTime)

	newFrom := func(origin, key string) Job {
		t.Helper()
		job, _, err := store.CreateJob(t.Context(), NewJob{
			Source:    origin,
			Origin:    origin,
			Repo:      "owner/repo",
			Title:     key,
			Body:      "Do work",
			Agent:     "default",
			CreatedBy: "alice",
			SourceKey: key,
		})
		if err != nil {
			t.Fatal(err)
		}
		return job
	}

	runningJob := newFrom("linear", "linear:1")
	if _, err := store.QueueRun(t.Context(), runningJob.ID, "claude", nil); err != nil {
		t.Fatal(err)
	}
	if claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, start.Add(time.Hour), func(_ runstore.Run, cand Job) bool { return cand.ID == runningJob.ID }); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	queuedJob := newFrom("linear", "linear:2")
	prReadyJob := newFrom("linear", "linear:3")
	if _, _, err := store.Apply(t.Context(), prReadyJob.ID, endedAsPR(jobs.PRReady, 7)); err != nil {
		t.Fatal(err)
	}
	doneJob := newFrom("api", "api:1")
	if _, _, err := store.Apply(t.Context(), doneJob.ID, moveTo(jobs.Done)); err != nil {
		t.Fatal(err)
	}
	failedJob := newFrom("web", "web:1")
	if _, _, err := store.Apply(t.Context(), failedJob.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	cancelledJob := newFrom("web", "web:2")
	if _, err := store.Cancel(t.Context(), cancelledJob.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	// Synthetic "running" and "queued" state filters distinguish active working jobs.
	runningPage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{"running"}})
	if err != nil || len(runningPage.Jobs) != 1 || runningPage.Jobs[0].ID != runningJob.ID || runningPage.Total != 1 {
		t.Fatalf("runningPage = %+v, err = %v", runningPage, err)
	}
	queuedPage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{"queued"}})
	if err != nil || len(queuedPage.Jobs) != 1 || queuedPage.Jobs[0].ID != queuedJob.ID || queuedPage.Total != 1 {
		t.Fatalf("queuedPage = %+v, err = %v", queuedPage, err)
	}

	// Multi-state filter done + pr_ready matches both done jobs and still reports full counts and sources.
	donePage, err := store.ListJobsPage(t.Context(), JobFilter{States: []string{string(jobs.Done), string(jobs.PRReady)}, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(donePage.Jobs) != 1 || donePage.Total != 2 || !donePage.HasMore {
		t.Fatalf("donePage = %+v", donePage)
	}
	wantCounts := FilterCounts{Queued: 1, Running: 1, Done: 2, Failed: 1, NeedsPerson: 1, Cancelled: 1}
	if donePage.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", donePage.Counts, wantCounts)
	}
	if len(donePage.Sources) != 3 || donePage.Sources[0] != "api" || donePage.Sources[1] != "linear" || donePage.Sources[2] != "web" {
		t.Fatalf("sources = %v", donePage.Sources)
	}

	// Filtering by source scopes counts to that source, while sources keeps every available source.
	linearPage, err := store.ListJobsPage(t.Context(), JobFilter{Source: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	wantLinearCounts := FilterCounts{Queued: 1, Running: 1, Done: 1, NeedsPerson: 1}
	if linearPage.Total != 3 || linearPage.Counts != wantLinearCounts || len(linearPage.Sources) != 3 {
		t.Fatalf("linearPage = total=%d counts=%+v sources=%v", linearPage.Total, linearPage.Counts, linearPage.Sources)
	}
}

func TestListBoardJobsCapsDoneTo20AndKeepsActiveUncapped(t *testing.T) {
	store := openStore(t)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	advance := func() time.Time {
		tick++
		return start.Add(time.Duration(tick) * time.Minute)
	}
	store.SetClock(advance)

	// Create 22 active jobs FIRST (older than all finished jobs) plus 2 in-review
	// (pr_ready) jobs to prove neither queued/running nor in-review jobs are dropped
	// when finished jobs exceed 20.
	activeIDs := map[string]bool{}
	for i := range 22 {
		job := createJob(t, store, fmt.Sprintf("api:active:%d", i))
		activeIDs[job.ID] = true
	}
	reviewIDs := map[string]bool{}
	for i := range 2 {
		job := createJob(t, store, fmt.Sprintf("api:review:%d", i))
		if _, _, err := store.Apply(t.Context(), job.ID, moveTo(jobs.PRReady)); err != nil {
			t.Fatal(err)
		}
		reviewIDs[job.ID] = true
	}

	// Create 25 finished jobs afterward.
	finished := make([]Job, 0, 25)
	for i := range 25 {
		job := createJob(t, store, fmt.Sprintf("api:done:%d", i))
		state := jobs.Done
		if i%3 == 1 {
			state = jobs.Failed
		} else if i%3 == 2 {
			state = jobs.Cancelled
		}
		if _, _, err := store.Apply(t.Context(), job.ID, moveTo(state)); err != nil {
			t.Fatal(err)
		}
		finished = append(finished, job)
	}

	page, err := store.ListBoardJobs(t.Context(), JobFilter{}, DefaultBoardDoneLimit)
	if err != nil {
		t.Fatal(err)
	}
	if page.DoneTotal == nil || *page.DoneTotal != 25 || page.DoneLimit == nil || *page.DoneLimit != 20 || !page.HasMore {
		t.Fatalf("done metadata = total=%v limit=%v has_more=%v", page.DoneTotal, page.DoneLimit, page.HasMore)
	}
	if page.Total != 49 || len(page.Jobs) != 44 {
		t.Fatalf("total=%d len=%d, want total=49 len=44 (22 active + 2 review + 20 done)", page.Total, len(page.Jobs))
	}

	gotActive := 0
	gotReview := 0
	gotDone := make([]string, 0, 20)
	for _, job := range page.Jobs {
		if job.State == jobs.Working {
			if !activeIDs[job.ID] {
				t.Fatalf("unexpected active job %s", job.ID)
			}
			gotActive++
		} else if job.State == jobs.PRReady {
			if !reviewIDs[job.ID] {
				t.Fatalf("unexpected review job %s", job.ID)
			}
			gotReview++
		} else {
			gotDone = append(gotDone, job.ID)
		}
	}
	if gotActive != 22 || gotReview != 2 {
		t.Fatalf("active=%d review=%d, want 22 and 2", gotActive, gotReview)
	}
	if len(gotDone) != 20 {
		t.Fatalf("done count = %d, want 20", len(gotDone))
	}
	// The 20 done jobs are the most recently updated ones, newest first.
	for i := range 20 {
		want := finished[24-i].ID
		if gotDone[i] != want {
			t.Fatalf("done[%d] = %s, want %s", i, gotDone[i], want)
		}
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

func TestRerunReopensAnEndedJob(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:rerun")
	if _, err := store.Rerun(t.Context(), job.ID, "alice"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("working: err = %v", err)
	}
	if _, _, err := store.Apply(t.Context(), job.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice")
	if err != nil || again.State != jobs.Working {
		t.Fatalf("job = %+v, err = %v", again, err)
	}
	entries, _ := store.Entries(t.Context(), job.ID)
	last := entries[len(entries)-1]
	if last.Kind != EntryComment || last.Author != "alice" {
		t.Fatalf("entry = %+v", last)
	}
	if turns, _ := store.TurnsSinceHuman(t.Context(), job.ID); turns != 0 {
		t.Fatalf("turns = %d", turns)
	}
	if _, err := store.Rerun(t.Context(), "j_missing", "alice"); err != ErrNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestAClaimLooksPastRunsTheRunnerCannotTake(t *testing.T) {
	store := openStore(t)
	previous := claimPage
	claimPage = 2
	t.Cleanup(func() { claimPage = previous })
	var wanted Job
	for index := range 5 {
		job := createJob(t, store, fmt.Sprintf("k%d", index))
		if _, err := store.QueueRun(t.Context(), job.ID, "steps", nil); err != nil {
			t.Fatal(err)
		}
		wanted = job
	}
	accept := func(_ runstore.Run, job Job) bool { return job.ID == wanted.ID }
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"steps"}, time.Now().Add(time.Minute), accept)
	if err != nil || claim == nil || claim.Job.ID != wanted.ID {
		t.Fatalf("claim = %+v, err = %v", claim, err)
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", []string{"steps"}, time.Now().Add(time.Minute), accept); err != nil || none != nil {
		t.Fatalf("claim = %+v, err = %v", none, err)
	}
}

// ENG-132: a run cancelled while running is only told to stop at its next
// heartbeat. Running the job again before then must not revive it.
func TestACancelledRunNeverLandsOnTheRerun(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:cancel-rerun")
	old := claimRun(t, store, job).Run
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Rerun(t.Context(), job.ID, "alice"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("rerun while the cancelled run is still going: err = %v", err)
	}
	if stop, err := store.RenewLease(t.Context(), old.ID, time.Now().Add(time.Minute)); err != nil || !stop {
		t.Fatalf("stop = %v, err = %v", stop, err)
	}

	// Even with the job working again, the cancelled run stays cancelled.
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET state=? WHERE id=?`, jobs.Working, job.ID); err != nil {
		t.Fatal(err)
	}
	if stop, err := store.RenewLease(t.Context(), old.ID, time.Now().Add(time.Minute)); err != nil || !stop {
		t.Fatalf("revived: stop = %v, err = %v", stop, err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: old.ID, Status: runs.Succeeded}, endedAs(jobs.PRReady), nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Job(t.Context(), job.ID); got.State != jobs.Working {
		t.Fatalf("the cancelled run's result landed: state = %s", got.State)
	}
	if got, _ := store.runs.Get(t.Context(), old.ID); got.Status != runs.Cancelled {
		t.Fatalf("old run status = %s", got.Status)
	}
}

func TestRerunWaitsForTheCancelledRunToEnd(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:cancel-wait")
	old := claimRun(t, store, job).Run
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: old.ID, Status: runs.Cancelled}, endedAs(jobs.Failed), nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice")
	if err != nil || again.State != jobs.Working {
		t.Fatalf("job = %+v, err = %v", again, err)
	}
	next := claimRun(t, store, again).Run
	if stop, err := store.RenewLease(t.Context(), next.ID, time.Now().Add(time.Minute)); err != nil || stop {
		t.Fatalf("the rerun was told to stop: stop = %v, err = %v", stop, err)
	}
	completeRun(t, store, next.ID, jobs.PRReady)
	if got, _ := store.Job(t.Context(), job.ID); got.State != jobs.PRReady {
		t.Fatalf("state = %s", got.State)
	}
}

func TestReplyAfterAMergeForgetsTheMergedPullRequest(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:reply-merged")
	run := claimRun(t, store, job).Run
	merged := time.Now().Add(-time.Hour)
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: run.ID, Status: runs.Succeeded}, jobs.RunEnded{
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "merged"},
		PR:     &jobs.PR{Number: 7, Merged: true, ChangedAt: merged},
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Rerun(t.Context(), job.ID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if again.PRNumber != 0 || again.MergedAt != nil || again.PRState != "" || again.PreviousPRNumber != 7 {
		t.Fatalf("stale pull request: number = %d, previous = %d, merged_at = %v, state = %q", again.PRNumber, again.PreviousPRNumber, again.MergedAt, again.PRState)
	}
	// A subsequent rerun after failing with no PR preserves PreviousPRNumber.
	second := claimRun(t, store, again).Run
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: second.ID, Status: runs.Failed}, failedWith("boom"), nil, nil); err != nil {
		t.Fatal(err)
	}
	third, err := store.Rerun(t.Context(), job.ID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if third.PRNumber != 0 || third.PreviousPRNumber != 7 {
		t.Fatalf("after second rerun: number = %d, previous = %d", third.PRNumber, third.PreviousPRNumber)
	}
}

func TestReplyToAnOpenPullRequestKeepsIt(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:reply-open")
	run := claimRun(t, store, job).Run
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: run.ID, Status: runs.Succeeded}, endedAsPR(jobs.PRReady, 7), nil, nil); err != nil {
		t.Fatal(err)
	}
	again, err := store.Reply(t.Context(), job.ID, "alice", []jobs.Comment{{Body: "Rename it."}})
	if err != nil {
		t.Fatal(err)
	}
	if again.PRNumber != 7 {
		t.Fatalf("pr_number = %d", again.PRNumber)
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

func TestDeleteJobRemovesAllRelatedRows(t *testing.T) {
	ctx := t.Context()

	populate := func(t *testing.T, store *Store, key string, finalState jobs.State) (Job, string, string) {
		t.Helper()
		job := createJob(t, store, key)
		claim := claimRun(t, store, job)
		if _, err := store.runs.IngestEvents(ctx, claim.Run.ID, []json.RawMessage{
			json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:01:00Z","type":"step.started","message":"name=work"}`),
		}); err != nil {
			t.Fatalf("IngestRunEvents: %v", err)
		}
		completion := runstore.Completion{
			RunID:      claim.Run.ID,
			Status:     runs.Failed,
			FailedStep: "work",
			Stages:     []runnerv1.StageResult{{Name: "work", Kind: "step", State: string(runs.Failed), DurationMillis: 100}},
			Patch:      []byte("diff --git a/a b/a\n"),
			Checkpoint: &runnerv1.Checkpoint{
				FailedStep:   "work",
				HeadSHA:      "abc123",
				BaseRef:      "main",
				Patch:        []byte("patch"),
				ControlFiles: map[string]string{"note.txt": "hi"},
			},
		}
		if _, _, err := store.CompleteRun(ctx, completion, endedAs(jobs.Failed), nil, nil); err != nil {
			t.Fatalf("CompleteRun: %v", err)
		}
		// Rerun once to record a human touch, then settle into finalState.
		if _, err := store.Rerun(ctx, job.ID, "alice"); err != nil {
			t.Fatalf("Rerun: %v", err)
		}
		checkpointRunID := claim.Run.ID
		if finalState == jobs.Cancelled {
			if _, err := store.Cancel(ctx, job.ID, "alice"); err != nil {
				t.Fatalf("Cancel: %v", err)
			}
		} else {
			claim2 := claimRun(t, store, job)
			if finalState == jobs.Failed {
				checkpointRunID = claim2.Run.ID
				if _, _, err := store.CompleteRun(ctx, runstore.Completion{
					RunID:      claim2.Run.ID,
					Status:     runs.Failed,
					FailedStep: "work",
					Checkpoint: &runnerv1.Checkpoint{
						FailedStep: "work",
						HeadSHA:    "def456",
						BaseRef:    "main",
						Patch:      []byte("patch2"),
					},
				}, endedAs(jobs.Failed), nil, nil); err != nil {
					t.Fatalf("CompleteRun(failed): %v", err)
				}
			} else {
				completeRun(t, store, claim2.Run.ID, finalState)
			}
		}
		if err := store.MarkReported(ctx, job.ID, jobs.MilestoneStarted); err != nil {
			t.Fatalf("MarkReported: %v", err)
		}
		return job, claim.Run.ID, checkpointRunID
	}

	count := func(t *testing.T, store *Store, query string, arg any) int {
		t.Helper()
		var n int
		if err := store.q().QueryRowContext(ctx, query, arg).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}

	for _, state := range []jobs.State{jobs.Done, jobs.Failed, jobs.Cancelled, jobs.PRReady} {
		t.Run(string(state), func(t *testing.T) {
			store := openStore(t)
			victim, victimRunID, victimCheckpointRunID := populate(t, store, "victim:"+string(state), state)
			survivor, survivorRunID, survivorCheckpointRunID := populate(t, store, "survivor:"+string(state), jobs.Failed)

			if err := store.DeleteJob(ctx, victim.ID); err != nil {
				t.Fatalf("DeleteJob(%s): %v", state, err)
			}

			if _, err := store.Job(ctx, victim.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("deleted job lookup = %v, want ErrNotFound", err)
			}
			for _, check := range []struct {
				name, query string
				arg         any
			}{
				{"jobs", `SELECT COUNT(*) FROM jobs WHERE id=?`, victim.ID},
				{"runs", `SELECT COUNT(*) FROM runs WHERE job_id=?`, victim.ID},
				{"run_activity_events", `SELECT COUNT(*) FROM run_activity_events WHERE run=?`, victimRunID},
				{"run_progress", `SELECT COUNT(*) FROM run_progress WHERE run=?`, victimRunID},
				{"run_stages", `SELECT COUNT(*) FROM run_stages WHERE run=?`, victimRunID},
				{"run_patches", `SELECT COUNT(*) FROM run_patches WHERE run=?`, victimRunID},
				{"run_checkpoints", `SELECT COUNT(*) FROM run_checkpoints WHERE run=?`, victimCheckpointRunID},
				{"job_entries", `SELECT COUNT(*) FROM job_entries WHERE job_id=?`, victim.ID},
				{"tracker_reports", `SELECT COUNT(*) FROM tracker_reports WHERE job_id=?`, victim.ID},
				{"human_touches", `SELECT COUNT(*) FROM human_touches WHERE job_id=?`, victim.ID},
			} {
				if n := count(t, store, check.query, check.arg); n != 0 {
					t.Fatalf("%s still has %d rows for deleted job", check.name, n)
				}
			}

			// Ensure sibling job and its child rows were untouched.
			if _, err := store.Job(ctx, survivor.ID); err != nil {
				t.Fatalf("survivor job missing: %v", err)
			}
			for _, check := range []struct {
				name, query string
				arg         any
			}{
				{"runs", `SELECT COUNT(*) FROM runs WHERE job_id=?`, survivor.ID},
				{"run_activity_events", `SELECT COUNT(*) FROM run_activity_events WHERE run=?`, survivorRunID},
				{"run_progress", `SELECT COUNT(*) FROM run_progress WHERE run=?`, survivorRunID},
				{"run_stages", `SELECT COUNT(*) FROM run_stages WHERE run=?`, survivorRunID},
				{"run_patches", `SELECT COUNT(*) FROM run_patches WHERE run=?`, survivorRunID},
				{"run_checkpoints", `SELECT COUNT(*) FROM run_checkpoints WHERE run=?`, survivorCheckpointRunID},
				{"job_entries", `SELECT COUNT(*) FROM job_entries WHERE job_id=?`, survivor.ID},
				{"tracker_reports", `SELECT COUNT(*) FROM tracker_reports WHERE job_id=?`, survivor.ID},
				{"human_touches", `SELECT COUNT(*) FROM human_touches WHERE job_id=?`, survivor.ID},
			} {
				if n := count(t, store, check.query, check.arg); n == 0 {
					t.Fatalf("survivor %s lost its rows", check.name)
				}
			}
		})
	}
}

func TestDeleteJobRejectsWorkingActiveRunsAndMissing(t *testing.T) {
	ctx := t.Context()

	t.Run("missing", func(t *testing.T) {
		store := openStore(t)
		if err := store.DeleteJob(ctx, "j_missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing job = %v, want ErrNotFound", err)
		}
	})

	t.Run("working and queued", func(t *testing.T) {
		store := openStore(t)
		working := createJob(t, store, "api:working")
		if err := store.DeleteJob(ctx, working.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("working job = %v, want jobs.ErrStillWorking", err)
		}
		if _, err := store.QueueRun(ctx, working.ID, "claude", nil); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, working.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("queued job = %v, want jobs.ErrStillWorking", err)
		}
	})

	t.Run("cancelled with active run", func(t *testing.T) {
		store := openStore(t)
		running := createJob(t, store, "api:running-cancel")
		claim := claimRun(t, store, running)
		if claim.Run.JobID != running.ID {
			t.Fatalf("claimed run for %s, want %s", claim.Run.JobID, running.ID)
		}
		if _, err := store.Cancel(ctx, running.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, running.ID); !errors.Is(err, jobs.ErrStillWorking) {
			t.Fatalf("cancelled job with active run = %v, want jobs.ErrStillWorking", err)
		}
		if _, err := store.Job(ctx, running.ID); err != nil {
			t.Fatalf("refused deletion should leave job intact: %v", err)
		}

		// Once the running run finishes, the cancelled job can be deleted.
		if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, endedAs(jobs.Done), nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteJob(ctx, running.ID); err != nil {
			t.Fatalf("DeleteJob after run ended = %v", err)
		}
		if _, err := store.Job(ctx, running.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted job lookup = %v, want ErrNotFound", err)
		}
	})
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
