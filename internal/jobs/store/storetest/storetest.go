// Package storetest takes a job through a run with the steps of the store.
package storetest

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func EndRun(t testing.TB, store *jobstore.Store, jobID string, ended jobs.RunEnded) record.Job {
	t.Helper()
	ctx := t.Context()
	run, queued, err := store.QueuedRunOf(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if !queued {
		if run, err = store.QueueRun(ctx, jobID, "claude", nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	mine := func(_ record.Run, job record.Job) bool { return job.ID == jobID }
	claim, err := store.ClaimRun(ctx, "storetest", []string{run.Harness}, store.Now().Add(time.Hour), mine, nil)
	if err != nil || claim == nil {
		t.Fatalf("claim the run of job %s = (%+v, %v)", jobID, claim, err)
	}
	completion := record.Completion{RunID: claim.Run.ID, Status: ended.Status, Report: ended.Report}
	if ended.Gate != nil {
		completion.Checkpoint = &runnerv1.Checkpoint{FailedStep: ended.Gate.Step}
	}
	job, moved, err := store.CompleteRun(ctx, completion, ended.Ending, nil, nil)
	if err != nil || !moved {
		t.Fatalf("complete run %s = (%v, %v), want the job moved", claim.Run.ID, moved, err)
	}
	return job
}
