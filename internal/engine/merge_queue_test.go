package engine

import (
	"context"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestAMergeByTheQueueThatJidokaQueuedIsJidokas(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	pull.Queue = true
	for range 2 {
		checkPRs(t, e)
	}
	if got := jobOf(t, e, job.ID); len(pull.Merged) != 1 || got.State != jobs.PRReady {
		t.Fatalf("merges %q, job %s; want the merge sent once and the job waiting for the queue", pull.Merged, got.State)
	}

	pull.PR.State, pull.PR.Queued, pull.PR.MergeSHA = forge.PRMerged, false, "queue-merge"
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		return &forge.PR{Number: 42, Merged: true, MergeSHA: "queue-merge"}, nil
	}
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || got.MergedBy != jobs.MergedByJidoka {
		t.Fatalf("job = %s, %s, merged by %q; want done and merged by Jidoka", got.State, got.PRState, got.MergedBy)
	}
	if pull.BranchDeleted != 1 {
		t.Fatalf("branch deleted %d times; want once, since the queue leaves it", pull.BranchDeleted)
	}
}
