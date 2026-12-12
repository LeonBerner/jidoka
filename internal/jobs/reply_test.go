package jobs

import (
	"errors"
	"slices"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func reply(body string) Reply {
	return Reply{By: "ana", Comments: []Comment{{Body: body}}}
}

// A reply to a job whose run is going is logged at once and never stops the
// run. It waits for the job's next run instead.
func TestAReplyNeverStopsTheRunThatIsGoing(t *testing.T) {
	running := Job{State: Working, HoldsPlace: true, UpdatedAt: t0}
	next, effects := decide(t, running, reply("Use the existing helper."), now)
	if next.State != Working || !next.Replied || !next.HoldsPlace {
		t.Fatalf("job = %+v, want working with the reply waiting", next)
	}
	want := []Effect{Note{By: "ana", Comment: Comment{Body: "Use the existing helper."}}, RecordTouch{Touch: TouchReply, By: "ana"}}
	if !slices.Equal(effects, want) {
		t.Fatalf("effects = %v, want %v", effects, want)
	}
}

// A run that ends while a reply waits does not end the job, send it to review
// or leave it to its merge gate run. The job runs again from its first step,
// and that run reads the reply. Nobody is told the job needs them.
func TestARunThatEndsWhileAReplyWaitsRunsTheJobAgain(t *testing.T) {
	replied := Job{State: Working, Replied: true, HoldsPlace: true, UpdatedAt: t0}
	for name, ended := range map[string]RunEnded{
		"no change": succeeded(runnerv1.OutcomeNoChange, "Nothing to do."),
		"failed":    {Run: "run_2", Status: runs.Failed, Report: &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Lint failed."}},
		"pull request ready": with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.Handover = openPR, &Handover{Watch: "watch-1", MergeGate: &MergeGate{Decision: "approve"}}
		}),
		"pull request for the merge gate run": with(succeeded(runnerv1.OutcomePRReady, "Opened a fix."), func(e *RunEnded) {
			e.PR, e.MergeGateHead = openPR, "abc123"
		}),
	} {
		next, effects := decide(t, replied, ended, now)
		if next.State != Working || next.Replied || next.MergeGateHead != "" || next.Shipping != "" || next.MergeGateDecision != "" || next.ResumeFromStep != "" {
			t.Errorf("%s: job = %+v, want a run from the first step that reads the reply", name, next)
		}
		if slices.ContainsFunc(effects, func(effect Effect) bool { _, ok := effect.(Notify); return ok }) {
			t.Errorf("%s: effects = %v, want no notice", name, effects)
		}
	}
}

// A run that ended while a reply waited and merged its pull request lets go of
// it, as a reply just after the run would: the next run opens its own.
func TestARunThatMergedWhileAReplyWaitedLetsGoOfItsPullRequest(t *testing.T) {
	replied := Job{State: Working, Replied: true, UpdatedAt: t0}
	merged := with(succeeded(runnerv1.OutcomeNoChange, "Merged it."), func(e *RunEnded) {
		e.PR = &PR{Number: 7, Merged: true, OpenedAt: t0, ChangedAt: t0.Add(time.Hour)}
	})
	next, effects := decide(t, replied, merged, now)
	if next.State != Working || next.PRNumber != 0 || next.PreviousPRNumber != 7 || next.MergedAt != nil {
		t.Fatalf("job = %+v, want working with pull request 7 let go", next)
	}
	if !slices.Contains(effects, Effect(ForgetTouches{})) {
		t.Fatalf("effects = %v, want the touches on pull request 7 forgotten", effects)
	}
}

// Several replies during one run lead to one more run. A run reads every reply
// sent before a runner takes it, so it ends the job as any run would.
func TestRepliesDuringOneRunLeadToOneMoreRun(t *testing.T) {
	job := Job{State: Working, UpdatedAt: t0}
	job, _ = decide(t, job, RunStarted{Run: "run_1"}, now)
	job, _ = decide(t, job, reply("Use the existing helper."), now)
	job, _ = decide(t, job, reply("And keep the old name as an alias."), now)
	nothing := succeeded(runnerv1.OutcomeNoChange, "Nothing to do.")
	job, _ = decide(t, job, nothing, now)
	if job.State != Working || job.Replied {
		t.Fatalf("after the first run: job = %+v, want one more run, which reads the replies", job)
	}
	job, _ = decide(t, job, RunStarted{Run: "run_2"}, now)
	job, _ = decide(t, job, nothing, now)
	if job.State != Done {
		t.Fatalf("after the second run: job = %+v, want done", job)
	}
}

// A reply to a job at a gate waits for the run its approval starts, and a
// denial drops it with the job.
func TestAReplyAtAGateWaitsForTheRunAfterIt(t *testing.T) {
	waiting := Job{State: Waiting, Gate: &Gate{Step: "approve", WaitingSince: at(t0)}, HoldsPlace: true, UpdatedAt: t0}
	job, _ := decide(t, waiting, reply("Keep the migration reversible."), now)
	if job.State != Waiting || !job.Replied {
		t.Fatalf("job = %+v, want waiting with the reply waiting", job)
	}
	denied, _ := decide(t, job, GateDenied{By: "ana"}, now)
	if denied.State != Cancelled || denied.Replied {
		t.Fatalf("after a denial: job = %+v, want cancelled with no reply waiting", denied)
	}
	job, _ = decide(t, job, GateApproved{By: "ana", NextStep: "implement", CheckpointRun: "run_1"}, now)
	job, _ = decide(t, job, RunStarted{Run: "run_2"}, now)
	if job.State != Working || job.Replied || job.ResumeFromStep != "implement" {
		t.Fatalf("after the run after the gate started: job = %+v, want it to have read the reply", job)
	}
}

// A reply to a job with no run going runs it again at once, unless a run of it,
// or of another job of its automation, is still going.
func TestAReplyToAJobWithNoRunGoingRunsItAgain(t *testing.T) {
	for _, job := range []Job{
		{State: PRReady, PRNumber: 7, PRState: PROpen, PRStateAt: at(t0), Shipping: "watch-1", UpdatedAt: t0},
		{State: Done, PRNumber: 7, PRState: PRMerged, MergedAt: at(t0), UpdatedAt: t0},
		{State: Failed, UpdatedAt: t0},
		{State: Cancelled, UpdatedAt: t0},
	} {
		next, effects := decide(t, job, reply("Rename it."), now)
		if next.State != Working || next.Replied || next.Shipping != "" {
			t.Errorf("a %s job: became %+v, want working, its next run to read the reply", job.State, next)
		}
		if !slices.Contains(effects, Effect(RecordTouch{Touch: TouchReply, By: "ana"})) {
			t.Errorf("a %s job: effects = %v, want the reply recorded as a touch", job.State, effects)
		}
		busy := reply("Rename it.")
		busy.Busy = true
		if _, _, err := Decide(job, busy, now); !errors.Is(err, ErrStillWorking) {
			t.Errorf("a %s job with a run still going: err = %v, want %v", job.State, err, ErrStillWorking)
		}
	}
}
