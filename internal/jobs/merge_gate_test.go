package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// A run that opens a pull request leaves the job working: its next run is the
// merge gate run, which judges the head the run left, and the job is ready for
// review only once that run hands the pull request over.
func TestAPullRequestWaitsForItsMergeGateRun(t *testing.T) {
	job := Job{State: Working, UpdatedAt: t0}
	opened := with(succeeded(runnerv1.OutcomeNoChange, "Opened a fix."), func(e *RunEnded) { e.PR, e.MergeGateHead = openPR, "abc123" })
	job, _ = decide(t, job, opened, now)
	if job.State != Working || job.MergeGateHead != "abc123" || job.PRNumber != 7 || job.ResumeFromStep != "" {
		t.Fatalf("after the pull request opened: job = %+v, want working toward the merge gate run of abc123", job)
	}

	// A lost runner runs the merge gate run again, at the same head.
	lost := RunEnded{Run: "run_2", Status: runs.Interrupted, Retry: RetryPolicies{RunnerLost: {Retries: 2}}}
	job, _ = decide(t, job, lost, now)
	if job.State != Working || job.MergeGateHead != "abc123" {
		t.Fatalf("after a lost runner: job = %+v, want the merge gate run of abc123 again", job)
	}

	judged := with(succeeded(runnerv1.OutcomeNoChange, "Merges once its checks pass."), func(e *RunEnded) {
		e.PR = openPR
		e.Handover = &Handover{Watch: "watch-1", MergeGate: &MergeGate{Decision: "approve", Risk: "low"}}
	})
	job, _ = decide(t, job, judged, now)
	if job.State != PRReady || job.Shipping != "watch-1" || job.MergeGateDecision != "approve" || job.MergeGateHead != "" {
		t.Fatalf("after the merge gate run: job = %+v, want ready for review and shipping", job)
	}
}

// A reply that arrives before a pull request is judged is worked on first. The
// merge gate run reads no reply, so once it ends the job runs from its first
// step again, and the merge gate run waits for the pull request that run leaves.
func TestAReplyBeforeTheMergeGateRunRunsTheJobAgainFirst(t *testing.T) {
	job := Job{State: Working, MergeGateHead: "abc123", PRNumber: 7, UpdatedAt: t0}
	job, _ = decide(t, job, Reply{By: "ana", Comments: []Comment{{Body: "Also fix the docs."}}}, now)
	job, _ = decide(t, job, RunStarted{Run: "run_3"}, now)
	if !job.Replied {
		t.Fatalf("after the merge gate run started: job = %+v, want the reply still waiting", job)
	}
	judged := with(succeeded(runnerv1.OutcomeNoChange, "Left open."), func(e *RunEnded) {
		e.PR = openPR
		e.Handover = &Handover{Watch: "watch-1"}
	})
	job, _ = decide(t, job, judged, now)
	if job.State != Working || job.MergeGateHead != "" || job.ResumeFromStep != "" || job.Shipping != "" {
		t.Fatalf("job = %+v, want a run from the first step that reads the reply", job)
	}
}

// A merge gate run that fails past its retries fails the job and forgets the
// head, so running the job again starts from the first step.
func TestAFailedMergeGateRunFailsTheJob(t *testing.T) {
	waiting := Job{State: Working, MergeGateHead: "abc123", PRNumber: 7, UpdatedAt: t0}
	failed := RunEnded{Run: "run_3", Status: runs.Failed, Reason: "step merge-gate: exit 1", PR: openPR}
	job, _ := decide(t, waiting, failed, now)
	if job.State != Failed || job.MergeGateHead != "" {
		t.Fatalf("job = %+v, want failed with no merge gate run to come", job)
	}
	job, _ = decide(t, job, RunAgain{By: "alice"}, now.Add(time.Minute))
	if job.State != Working || job.MergeGateHead != "" || job.ResumeFromStep != "" {
		t.Fatalf("after run again: job = %+v, want a run from the first step", job)
	}
}
