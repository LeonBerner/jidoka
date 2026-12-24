package engine_test

import (
	"context"
	"errors"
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
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string, string) (*forge.PR, error) {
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

func TestAMergeWhoseAnswerIsLostIsJidokas(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	pull.MergeErr = forge.Classify(forge.Transient, errors.New("HTTP 502"))
	if _, err := e.Advance(t.Context(), job.ID); err == nil {
		t.Fatal("Advance returned nil, want the merge error")
	}
	if got := jobOf(t, e, job.ID); len(pull.Merged) != 1 || got.State != jobs.PRReady {
		t.Fatalf("merges %q, job %s; want the merge sent once and the job waiting", pull.Merged, got.State)
	}

	pull.PR.State, pull.PR.MergeSHA = forge.PRMerged, "merge1"
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string, string) (*forge.PR, error) {
		return &forge.PR{Number: 42, Merged: true, MergeSHA: "merge1"}, nil
	}
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || got.MergedBy != jobs.MergedByJidoka {
		t.Fatalf("job = %s, %s, merged by %q; want done and merged by Jidoka", got.State, got.PRState, got.MergedBy)
	}
	if pull.BranchDeleted != 1 {
		t.Fatalf("branch deleted %d times; want once, since a merge with no answer may leave it", pull.BranchDeleted)
	}
}
