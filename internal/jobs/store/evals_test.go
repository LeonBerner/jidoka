package jobstore

import (
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func jobIDs(listed []Job) []string {
	ids := make([]string, 0, len(listed))
	for _, job := range listed {
		ids = append(ids, job.ID)
	}
	return ids
}

// An eval is as new as its first eval job, so a job added to an old eval later
// does not move it up.
func TestEvalsListTheNewestFirstAndTheirJobsOldestFirst(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return at })
	original := createJob(t, store, "original")
	start := func(key, hash string) Job {
		t.Helper()
		at = at.Add(time.Minute)
		job, _, err := store.CreateJob(t.Context(), evalRequest(key, original.ID, saved.ForRun(hash, []byte(hash))))
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	oldest := start("eval:a:1", "hash-a")
	start("eval:b:1", "hash-b")
	newest := start("eval:c:1", "hash-c")
	addedLater := start("eval:a:2", "hash-a")

	if evals, err := store.Evals(t.Context(), 2); err != nil || !slices.Equal(evals, []string{"hash-c", "hash-b"}) {
		t.Fatalf("the newest two evals = %v, %v, want hash-c then hash-b", evals, err)
	}
	if evals, err := store.Evals(t.Context(), 20); err != nil || !slices.Equal(evals, []string{"hash-c", "hash-b", "hash-a"}) {
		t.Fatalf("evals = %v, %v", evals, err)
	}
	listed, err := store.EvalJobs(t.Context(), "hash-a", "hash-c")
	if want := []string{oldest.ID, newest.ID, addedLater.ID}; err != nil || !slices.Equal(jobIDs(listed), want) {
		t.Fatalf("the jobs of hash-a and hash-c = %v, %v, want %v", jobIDs(listed), err, want)
	}
	if listed, err := store.EvalJobs(t.Context()); err != nil || len(listed) != 0 {
		t.Fatalf("the jobs of no eval = %v, %v", jobIDs(listed), err)
	}
}

// An eval replays work that is over: a job of the pipelines it names that is
// done, has a pull request ready or failed. A cancelled or working job, a job of
// another pipeline and an eval job are left out.
func TestFinishedJobsOfListsTheJobsAnEvalMayReplayNewestFirst(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time { return at })
	ended := func(key, pipeline string, state jobs.State) Job {
		t.Helper()
		at = at.Add(time.Minute)
		made := request(key)
		made.Agent = pipeline
		job, _, err := store.CreateJob(t.Context(), made)
		if err != nil {
			t.Fatal(err)
		}
		switch state {
		case jobs.Working:
		case jobs.Cancelled:
			if _, err := store.Cancel(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
		default:
			completeRun(t, store, claimRun(t, store, job).Run.ID, state)
		}
		return job
	}
	done := ended("done", "default", jobs.Done)
	ready := ended("ready", "default", jobs.PRReady)
	ended("other", "other", jobs.Done)
	ended("cancelled", "default", jobs.Cancelled)
	failed := ended("failed", "review", jobs.Failed)
	ended("working", "default", jobs.Working)
	at = at.Add(time.Minute)
	replay, _, err := store.CreateJob(t.Context(), evalRequest("eval:hash:"+done.ID, done.ID, saved.ForRun("hash", []byte("x"))))
	if err != nil {
		t.Fatal(err)
	}
	completeRun(t, store, claimRun(t, store, replay).Run.ID, jobs.Done)

	pipelines := []string{"default", "review"}
	if got, err := store.FinishedJobsOf(t.Context(), pipelines, 0, 10); err != nil || !slices.Equal(got, []string{failed.ID, ready.ID, done.ID}) {
		t.Fatalf("finished jobs = %v, %v, want failed, ready and done, newest first", got, err)
	}
	if got, err := store.FinishedJobsOf(t.Context(), pipelines, 1, 1); err != nil || !slices.Equal(got, []string{ready.ID}) {
		t.Fatalf("the second page of one = %v, %v, want ready", got, err)
	}
	if got, err := store.FinishedJobsOf(t.Context(), nil, 0, 10); err != nil || len(got) != 0 {
		t.Fatalf("the finished jobs of no pipeline = %v, %v", got, err)
	}
}

// A job's first turn ends when it first leaves working and waiting. PR Steward
// running it again later starts a second turn, whose runs and merge gate are
// not the first's.
func TestFirstTurnsEndWhereEachJobFirstLeftWorkingAndWaiting(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	shipped := createJob(t, store, "shipped")
	lost := claimRun(t, store, shipped).Run.ID
	completeRun(t, store, lost, jobs.Working)
	retried := claimRun(t, store, shipped).Run.ID
	allowed := jobs.MergeGate{Decision: "approve", Risk: "low", Reason: "Safe."}
	toShip := jobstest.RunEnd{State: jobs.PRReady, PRNumber: 42, Shipping: `{"head":"sha1"}`, MergeGate: &allowed}.Ended()
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: retried, Status: runs.Succeeded}, toShip, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.StewardRequeue(ctx, reload(t, store, shipped.ID), StewardRequeueRequest{Retry: jobs.RetryPolicy{Retries: 2}, Prompt: "Fix the failing check."}); err != nil || !ok {
		t.Fatalf("requeued = %v, err = %v", ok, err)
	}
	steward := claimRun(t, store, shipped).Run.ID
	held := jobs.MergeGate{Decision: "human_review", Risk: "high", Reason: "Risky."}
	if _, _, err := store.CompleteRun(ctx, runstore.Completion{RunID: steward, Status: runs.Succeeded}, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 42, Shipping: `{"head":"sha2"}`, MergeGate: &held}.Ended(), nil, nil); err != nil {
		t.Fatal(err)
	}

	going := createJob(t, store, "going")
	running := claimRun(t, store, going).Run.ID
	fresh := createJob(t, store, "fresh")

	turns, err := store.FirstTurns(ctx, []string{shipped.ID, going.ID, fresh.ID, "j_missing"})
	if err != nil {
		t.Fatal(err)
	}
	if got := turns[shipped.ID]; !slices.Equal(got.Runs, []string{lost, retried}) || got.MergeGate != allowed {
		t.Fatalf("the shipped job's first turn = %+v, want runs %v judged %+v, without PR Steward's %s", got, []string{lost, retried}, allowed, steward)
	}
	if got := turns[going.ID]; !slices.Equal(got.Runs, []string{running}) || got.MergeGate != (jobs.MergeGate{}) {
		t.Fatalf("the first turn still going = %+v, want its run %s", got, running)
	}
	if got, ok := turns[fresh.ID]; !ok || len(got.Runs) != 0 {
		t.Fatalf("the first turn of a job with no run = %+v, %v", got, ok)
	}
	if _, ok := turns["j_missing"]; ok || len(turns) != 3 {
		t.Fatalf("turns = %+v, want none for a job with no log", turns)
	}
}
