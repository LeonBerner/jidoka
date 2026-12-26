package jobstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestClaimRunGivesOldestMatchingHarnessAndConsumesInput(t *testing.T) {
	store := openStore(t)
	first := createJob(t, store, "api:1")
	second := createJob(t, store, "api:2")
	if _, err := store.QueueRun(t.Context(), first.ID, "codex", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), second.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil)
	if err != nil || claim == nil || claim.Job.ID != second.ID || claim.Run.Runner != "runner-1" || claim.Run.Status != runs.Running {
		t.Fatalf("claim = %+v, err = %v", claim, err)
	}
	if claim.Entries[0].ConsumedByRun != claim.Run.ID {
		t.Fatalf("input not consumed: %+v", claim.Entries[0])
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now(), nil, nil); err != nil || none != nil {
		t.Fatalf("none = %v, err = %v", none, err)
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", nil, time.Now(), nil, nil); err != nil || none != nil {
		t.Fatalf("empty harness list: %v, %v", none, err)
	}
}

func TestCompleteRunAppliesTransitionAndStoresResult(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	tokens, cost := int64(12), 0.5
	report := &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Stuck"}
	_, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Report: report, Tokens: &tokens, Cost: &cost}, jobs.Ending{Report: report}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s", got.State)
	}
	run, _ := store.Run(t.Context(), claim.Run.ID)
	if run.Status != runs.Succeeded || *run.Tokens != 12 || *run.Cost != 0.5 || run.Report.Summary != "Stuck" || run.EndedAt == nil {
		t.Fatalf("run = %+v", run)
	}
	entries, _ := store.Entries(t.Context(), job.ID)
	if entries[1].Kind != record.EntryReport || entries[2].Kind != record.EntryMessage || entries[2].Body != "Stuck" {
		t.Fatalf("entries = %+v", entries)
	}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done).Ending, nil, nil); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("second completion: %v", err)
	}
}

func TestCompleteRunKeepsTheSavedPatch(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, err := store.RunPatch(t.Context(), claim.Run.ID); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("patch before completion: %v", err)
	}
	patch := []byte("Subject: [PATCH] Use Postgres\n\x00binary")
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Failed, Patch: patch}, jobstest.EndedAs(jobs.Failed).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	if body, err := store.RunPatch(t.Context(), claim.Run.ID); err != nil || string(body) != string(patch) {
		t.Fatalf("patch = %q, %v", body, err)
	}
	runs, err := store.RunsOf(t.Context(), job.ID)
	if err != nil || len(runs) != 1 || !runs[0].Patch {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
}

func TestARunWithoutAPatchSaysSo(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Failed}, jobstest.EndedAs(jobs.Failed).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	if run, err := store.Run(t.Context(), claim.Run.ID); err != nil || run.Patch {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	if _, err := store.RunPatch(t.Context(), claim.Run.ID); !errors.Is(err, record.ErrNotFound) {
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
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Failed, Stages: stages}, jobstest.EndedAs(jobs.Failed).Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	runs, err := store.RunsOf(t.Context(), job.ID)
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

func TestAReplyDuringARunWaitsForTheNextRun(t *testing.T) {
	for _, state := range []jobs.State{jobs.PRReady, jobs.Done, jobs.Failed} {
		t.Run(string(state), func(t *testing.T) {
			store := openStore(t)
			job := createJob(t, store, "api:1")
			first := claimRun(t, store, job)
			replied, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "Also this"}})
			if err != nil || replied.State != jobs.Working || !replied.Replied {
				t.Fatalf("Reply = (%+v, %v), want working with the reply waiting", replied, err)
			}
			if run, _ := store.Run(t.Context(), first.Run.ID); run.Status != runs.Running || run.CancelRequested {
				t.Fatalf("run after the reply = %+v, want it running on", run)
			}
			completeRun(t, store, first.Run.ID, state)
			if got := reload(t, store, job.ID); got.State != jobs.Working {
				t.Fatalf("after the run = %+v, want working", got)
			}
			second := claimRun(t, store, job)
			entries, err := store.Entries(t.Context(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			reply := entries[len(entries)-1]
			for _, entry := range entries {
				if entry.Body == "Also this" {
					reply = entry
				}
			}
			if reply.Kind != record.EntryComment || reply.Author != "bob" || reply.ConsumedByRun != second.Run.ID {
				t.Fatalf("reply entry = %+v, want a comment by bob read by run %s", reply, second.Run.ID)
			}
		})
	}
}

func TestEndedJobIgnoresTheCompletionOfItsCancelledRun(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	claim := claimRun(t, store, job)
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "early"}}); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("Reply before the run stopped: err = %v, want %v", err, jobs.ErrStillWorking)
	}
	_, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Done).Ending, nil, nil)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := reload(t, store, job.ID); got.State != jobs.Cancelled {
		t.Fatalf("state = %s", got.State)
	}
	if run, _ := store.Run(t.Context(), claim.Run.ID); run.Status != runs.Cancelled {
		t.Fatalf("status = %s", run.Status)
	}
	if again, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "late"}}); err != nil || again.State != jobs.Working {
		t.Fatalf("Reply after the run stopped = (%+v, %v), want the job running again", again, err)
	}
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
	if expired, err := store.ExpiredRuns(t.Context()); err != nil || len(expired) != 0 {
		t.Fatalf("expired = %v, err = %v", expired, err)
	}
	now = now.Add(2 * time.Minute)
	expired, err := store.ExpiredRuns(t.Context())
	if err != nil || len(expired) != 1 || expired[0].ID != claim.Run.ID {
		t.Fatalf("expired = %v, err = %v", expired, err)
	}
	if lost, moved, err := store.ExpireLease(t.Context(), claim.Run.ID, jobs.Ending{Retry: jobstest.Retrying}); err != nil || !moved || lost.State != jobs.Working || lost.Retried[jobs.RunnerLost] != 1 {
		t.Fatalf("ExpireLease = (%+v, %v, %v), want the job working on, retried once", lost, moved, err)
	}
	if run, _ := store.Run(t.Context(), claim.Run.ID); run.Status != runs.Interrupted {
		t.Fatalf("status = %s", run.Status)
	}
	if _, err := store.RenewLease(t.Context(), claim.Run.ID, now); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("expired run renewed: %v", err)
	}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{RunID: claim.Run.ID, Status: runs.Succeeded}, jobstest.EndedAs(jobs.Done).Ending, nil, nil); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("expired run completed: %v", err)
	}
	if _, err := store.RenewLease(t.Context(), "run_unknown", now); !errors.Is(err, record.ErrNotFound) {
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
	run, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Run(t.Context(), run.ID); got.Status != runs.Cancelled {
		t.Fatalf("status = %s", got.Status)
	}
	if claim, _ := store.ClaimRun(context.Background(), "r", []string{"claude"}, time.Now(), nil, nil); claim != nil {
		t.Fatal("cancelled run was claimed")
	}
}

func TestQueueRunRefusesAJobThatIsNotWorking(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0); !errors.Is(err, jobs.ErrNotWorking) {
		t.Fatalf("err = %v", err)
	}
	if claim, _ := store.ClaimRun(t.Context(), "r", []string{"claude"}, time.Now(), nil, nil); claim != nil {
		t.Fatal("a cancelled job got a run")
	}
}

func TestAJobWithARunGetsNoSecondOneAndDoesNotFail(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "api:1")
	run, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, claimed := range []bool{false, true} {
		if claimed {
			if claim, err := store.ClaimRun(t.Context(), "r", []string{"claude"}, time.Now().Add(time.Minute), nil, nil); err != nil || claim == nil {
				t.Fatalf("claim = %v, err = %v", claim, err)
			}
		}
		if _, err := store.QueueRun(t.Context(), job.ID, "claude", nil, 0); !errors.Is(err, jobs.ErrNoRunDue) {
			t.Fatalf("claimed = %v: a second run: err = %v", claimed, err)
		}
		if err := store.CannotRun(t.Context(), job.ID, "Its pipeline is gone."); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Job(t.Context(), job.ID); err != nil || got.State != jobs.Working {
			t.Fatalf("claimed = %v: state = %s, err = %v; want working beside run %s", claimed, got.State, err, run.ID)
		}
	}
}

func TestAwaitsRunSkipsActiveRunsAndOtherStates(t *testing.T) {
	store := openStore(t)
	waiting := createJob(t, store, "api:1")
	busy := createJob(t, store, "api:2")
	paused := createJob(t, store, "api:3")
	if _, err := store.QueueRun(t.Context(), busy.ID, "claude", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.apply(t.Context(), paused.ID, moveTo(jobs.PRReady)); err != nil {
		t.Fatal(err)
	}
	for _, job := range []record.Job{waiting, busy, paused} {
		awaits, err := store.AwaitsRun(t.Context(), job.ID)
		if err != nil || awaits != (job.ID == waiting.ID) {
			t.Fatalf("AwaitsRun(%s) = %v, err = %v", job.ID, awaits, err)
		}
	}
	if _, err := store.AwaitsRun(t.Context(), "missing"); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("AwaitsRun(missing) err = %v", err)
	}
}

func TestAClaimLooksPastRunsTheRunnerCannotTake(t *testing.T) {
	store := openStore(t)
	previous := claimPage
	claimPage = 2
	t.Cleanup(func() { claimPage = previous })
	var wanted record.Job
	for index := range 5 {
		job := createJob(t, store, fmt.Sprintf("k%d", index))
		if _, err := store.QueueRun(t.Context(), job.ID, "steps", nil, 0); err != nil {
			t.Fatal(err)
		}
		wanted = job
	}
	accept := func(_ record.Run, job record.Job) bool { return job.ID == wanted.ID }
	claim, err := store.ClaimRun(t.Context(), "runner-1", []string{"steps"}, time.Now().Add(time.Minute), accept, nil)
	if err != nil || claim == nil || claim.Job.ID != wanted.ID {
		t.Fatalf("claim = %+v, err = %v", claim, err)
	}
	if none, err := store.ClaimRun(t.Context(), "runner-1", []string{"steps"}, time.Now().Add(time.Minute), accept, nil); err != nil || none != nil {
		t.Fatalf("claim = %+v, err = %v", none, err)
	}
}
