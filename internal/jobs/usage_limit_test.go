package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runs"
)

var limitPolicy = RetryPolicies{UsageLimit: {Retries: 2, MaxWait: 24 * time.Hour}, RunFailed: {Retries: 3}}

// limited is a run that implement passed and a usage limit stopped at review.
// The run saved a checkpoint there with 20 minutes of the run timeout left.
func limited(run string, resets time.Time) RunEnded {
	return RunEnded{
		Run: run, Status: runs.Failed, Reason: "step review: exit status 75", Retry: limitPolicy,
		UsageLimit: &Limit{Harness: "Claude Code", ResetsAt: resets}, FailedStep: "review", Checkpoint: true, TimeoutLeft: millis(20 * 60_000),
	}
}

// A usage limit keeps the job working, and the job holds no runner until the
// limit resets. Then it resumes at the step that hit it, from that run's
// checkpoint.
// It counts apart from failed runs, tells nobody, and fails the job once the
// policy's waits are used up.
func TestAJobWaitsOutAUsageLimitAndResumesAtTheStepThatHitIt(t *testing.T) {
	resets := now.Add(3*time.Hour + 30*time.Minute)
	job := Job{State: Working, ResumeFromStep: "implement", ResumeCheckpointRun: "run_0", UpdatedAt: t0}
	for retry, run := range []string{"run_1", "run_2"} {
		next, effects, err := Decide(job, limited(run, resets), now)
		if err != nil {
			t.Fatal(err)
		}
		wantAt := resets.Add(limitGrace)
		if next.State != Working || next.RetryAt == nil || !next.RetryAt.Equal(wantAt) || next.UsageLimit == nil || next.UsageLimit.Harness != "Claude Code" {
			t.Fatalf("after limit %d: job = %+v, want working until %s", retry+1, next, wantAt)
		}
		if next.Retried[UsageLimit] != retry+1 || next.Retried[RunFailed] != 0 {
			t.Fatalf("after limit %d: retried = %v", retry+1, next.Retried)
		}
		if next.ResumeFromStep != "review" || next.ResumeCheckpointRun != run || next.RemainingTimeoutMillis == nil || *next.RemainingTimeoutMillis != 20*60_000 {
			t.Fatalf("after limit %d: the next run resumes at %q of %q with %v ms, want review of %s with 20m", retry+1, next.ResumeFromStep, next.ResumeCheckpointRun, next.RemainingTimeoutMillis, run)
		}
		want := []string{"Claude Code hit its usage limit. Resuming at review at 15:31 UTC (" + string(rune('1'+retry)) + " of 2)."}
		if got := posts(effects[1:]); !slices.Equal(got, want) {
			t.Fatalf("after limit %d: posts = %q, want %q", retry+1, got, want)
		}
		for _, effect := range effects[1:] {
			switch effect.(type) {
			case Notify, Tell:
				t.Fatalf("after limit %d: effects = %v; a waiting job needs nobody", retry+1, effects)
			}
		}
		if slices.ContainsFunc(effects, func(effect Effect) bool { _, ok := effect.(DropCheckpoints); return ok }) {
			t.Fatalf("after limit %d: effects = %v, want every checkpoint kept", retry+1, effects)
		}
		logged := effects[0].(Append).Body.(eventsv1.Ended)
		if logged.UsageLimit == nil || logged.ResumeFromStep != "review" || logged.Retry != retry+1 {
			t.Fatalf("after limit %d: log = %+v", retry+1, logged)
		}
		// The wait is over hours, so the job gives its place up.
		if next.HoldsPlace {
			t.Fatalf("after limit %d: the job holds its project's place for hours", retry+1)
		}
		job = next
	}
	next, effects := decide(t, job, limited("run_3", resets), now)
	if next.State != Failed || next.RetryAt != nil || next.UsageLimit != nil || next.Retried[RunFailed] != 0 {
		t.Fatalf("after the third limit: job = %+v, want failed without a retry", next)
	}
	want := "The run ended without a report: step review: exit status 75. Claude Code hit its usage limit, which resets at 15:30 UTC. The job has waited for a usage limit 2 times, as often as the pipeline allows."
	if got := posts(effects); !slices.Equal(got, []string{want}) {
		t.Fatalf("posts = %q, want %q", got, want)
	}
	if !slices.Contains(effects, Effect(Notify{NotifyFailed})) {
		t.Fatalf("effects = %v, want a person told", effects)
	}
}

func TestAUsageLimitPastTheLongestWaitFailsTheJob(t *testing.T) {
	ended := limited("run_1", now.Add(3*24*time.Hour))
	next, effects := decide(t, Job{State: Working, UpdatedAt: t0}, ended, now)
	if next.State != Failed || next.Retried != (Retries{}) {
		t.Fatalf("job = %+v, want failed", next)
	}
	if got := posts(effects); len(got) != 1 || !strings.HasSuffix(got[0], "Claude Code hit its usage limit, which resets at Jan 5 12:00 UTC. That is more than the 24h the pipeline waits.") {
		t.Fatalf("posts = %q", got)
	}
	never := limited("run_1", now.Add(time.Hour))
	never.Retry[UsageLimit] = RetryPolicy{}
	next, effects = decide(t, Job{State: Working, UpdatedAt: t0}, never, now)
	if got := posts(effects); next.State != Failed || len(got) != 1 || !strings.HasSuffix(got[0], "The pipeline waits for no usage limit.") {
		t.Fatalf("job = %+v, posts = %q", next, got)
	}
}

// A limit hit before or at checkout saved no checkpoint, so the run that
// ended runs again, as a retry does, once the limit resets. A short wait
// keeps the job's place.
func TestAUsageLimitWithoutACheckpointRunsTheRunAgain(t *testing.T) {
	ended := limited("run_2", now.Add(10*time.Minute))
	ended.Checkpoint, ended.UsageLimit.Harness = false, ""
	job := Job{State: Working, ResumeFromStep: "implement", ResumeCheckpointRun: "run_1", RemainingTimeoutMillis: millis(60_000), HoldsPlace: true, UpdatedAt: t0}
	next, effects := decide(t, job, ended, now)
	if next.State != Working || next.ResumeFromStep != "implement" || next.ResumeCheckpointRun != "run_1" || *next.RemainingTimeoutMillis != 60_000 || !next.HoldsPlace {
		t.Fatalf("job = %+v, want it to run again from implement of run_1, holding its place", next)
	}
	if got := posts(effects); !slices.Equal(got, []string{"Step review hit a usage limit. Running the run again at 12:11 UTC (1 of 2)."}) {
		t.Fatalf("posts = %q", got)
	}
	if slices.ContainsFunc(effects, func(effect Effect) bool { _, ok := effect.(DropCheckpoints); return ok }) {
		t.Fatalf("effects = %v, want the checkpoint it runs again from kept", effects)
	}
}

// Only a failed run that reported no failure of its own waits. A limit the step
// reported with a failure, or one that timed out, is a failed run.
func TestOnlyARunThatALimitStoppedWaits(t *testing.T) {
	reported := limited("run_1", now.Add(time.Hour))
	reported.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "Out of ideas."}
	timedOut := limited("run_1", now.Add(time.Hour))
	timedOut.Status = runs.TimedOut
	held := limited("run_1", now.Add(time.Hour))
	held.PushHeld = &PushHeld{Step: "review", Findings: []string{"a"}}
	for name, ended := range map[string]RunEnded{"reported": reported, "timed out": timedOut, "held": held} {
		next, _ := decide(t, Job{State: Working, UpdatedAt: t0}, ended, now)
		if next.UsageLimit != nil || next.Retried[UsageLimit] != 0 {
			t.Errorf("%s: job = %+v, want no wait for the limit", name, next)
		}
	}
}

// A reply while the job waits for a limit counts from zero but keeps the
// wait, since the limit has not reset.
func TestAReplyKeepsTheWaitForAUsageLimit(t *testing.T) {
	waiting, _ := decide(t, Job{State: Working, UpdatedAt: t0}, limited("run_1", now.Add(time.Hour)), now)
	next, _ := decide(t, waiting, Reply{By: "ana", Comments: []Comment{{Body: "Also fix the docs."}}}, now)
	if next.Retried[UsageLimit] != 0 || next.RetryAt == nil || !next.RetryAt.Equal(*waiting.RetryAt) || next.UsageLimit == nil || !next.Replied {
		t.Fatalf("job = %+v, want the wait kept and the count at zero", next)
	}
	cancelled, _ := decide(t, next, Cancel{By: "ana"}, now)
	if cancelled.UsageLimit != nil || cancelled.RetryAt != nil {
		t.Fatalf("cancelled job = %+v, want no wait", cancelled)
	}
}
