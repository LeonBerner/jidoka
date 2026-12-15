package engine

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// later moves the engine's clock on by d, and stops it there.
func later(e *Engine, d time.Duration) {
	at := e.now().Add(d)
	e.now = func() time.Time { return at }
}

// retryingPipeline is the test pipeline, named name, whose jobs retry as retry says.
func retryingPipeline(name string, retry factory.Retry) factory.Pipeline {
	pipeline := testPipeline()
	pipeline.Name, pipeline.Retry = name, retry
	return pipeline
}

// every is a retry policy of a pipeline: retries times, the first after backoff.
func every(retries int, backoff time.Duration) factory.RetryPolicy {
	return factory.RetryPolicy{Retries: &retries, Backoff: &backoff}
}

// failRun ends a run whose step failed.
func failRun(t *testing.T, e *Engine, run *runnerv1.RunRequest) {
	t.Helper()
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit status 1"})
}

// loseRunner ends a run its runner stopped by itself, as one whose runner was lost.
func loseRunner(t *testing.T, e *Engine, run *runnerv1.RunRequest) {
	t.Helper()
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Cancelled)})
}

// noRunQueued checks that advancing the working jobs queues no run for a runner to take.
func noRunQueued(t *testing.T, e *Engine, why string) {
	t.Helper()
	queueRuns(t, e)
	if run, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}}); err != nil || run != nil {
		t.Fatalf("%s, but a runner got run %+v (err = %v)", why, run, err)
	}
}

func TestAFailedRunIsRetriedAfterItsBackoffThenTheJobFails(t *testing.T) {
	e := newEngine(t)
	e.Factory.Pipelines["default"] = retryingPipeline("default", factory.Retry{RunFailed: every(1, time.Minute)})
	job := newJob(t, e, jobstore.NewJob{})
	failRun(t, e, assignRun(t, e))
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.RunFailed] != 1 || got.RetryAt == nil {
		t.Fatalf("job after the failed run = %+v, want working and waiting to retry", got)
	}
	if message := lastMessage(t, e, job.ID); message != "The run ended without a report: exit status 1. Retry 1 of 1 starts in 1m." {
		t.Fatalf("message = %q", message)
	}
	if notified := notices(t, e, job.ID); len(notified) != 0 {
		t.Fatalf("a job that retries needs nobody: %+v", notified)
	}

	later(e, 30*time.Second)
	noRunQueued(t, e, "the backoff has not passed")
	later(e, time.Minute)
	failRun(t, e, assignRun(t, e))
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.RetryAt != nil {
		t.Fatalf("job after the retry failed = %+v, want failed", got)
	}
	if message := lastMessage(t, e, job.ID); message != "The run ended without a report: exit status 1" {
		t.Fatalf("message = %q", message)
	}
}

// A pipeline that says nothing retries a lost runner twice, so its job runs
// three times in all, and never retries a failed run.
func TestALostRunnerIsRetriedAtMostThreeTimesInAll(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	loseRunner(t, e, assignRun(t, e))
	noRunQueued(t, e, "the backoff after a lost runner has not passed")
	for range 2 {
		later(e, time.Minute)
		loseRunner(t, e, assignRun(t, e))
	}
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("state = %s", got)
	}
	if message := lastMessage(t, e, job.ID); message != "Stopped after 3 attempts, because the runner was lost each time." {
		t.Fatalf("message = %q", message)
	}

	failed := newJob(t, e, jobstore.NewJob{Source: "api:failed"})
	failRun(t, e, assignRun(t, e))
	if got := state(t, e, failed.ID); got != jobs.Failed {
		t.Fatalf("a failed run with no retry: state = %s", got)
	}
}

// A run ends as the factory it was queued with says, whatever a reload changed since.
func TestARunRetriesAsTheFactoryItWasQueuedWithSays(t *testing.T) {
	const retrying = "description: Retry once.\nretry:\n  run_failed: { retries: 1 }\nsteps:\n  - name: only\n    run: echo\n"
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(retrying, "rules")))
	job := newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	e.Reload(loadSources(t, sourcesWith(quickPipeline, "rules")), e.RunTimeout, 0, e.Handle, e.AutoMerge, e.StewardRetries, e.Forges)
	failRun(t, e, run)
	if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.RunFailed] != 1 {
		t.Fatalf("job = %+v, want working, as the run's own factory retries a failed run", got)
	}
}

// A pipeline's checks_failed policy wins over github.steward_retries, even
// when that turns PR Steward off, and PR Steward's run waits for its backoff.
func TestPRStewardRetriesAsThePipelineSays(t *testing.T) {
	e := newEngine(t)
	pipeline := mergingPipeline()
	pipeline.Retry = factory.Retry{ChecksFailed: every(1, time.Minute)}
	e.Factory.Pipelines["default"] = pipeline
	e, pull, job := handedOverOn(t, e, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	e.StewardRetries = 0
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Working || got.Retried[jobs.ChecksFailed] != 1 || got.RetryAt == nil {
		t.Fatalf("job = %+v, want working and waiting for PR Steward's backoff", got)
	}
	noRunQueued(t, e, "PR Steward's backoff has not passed")
	later(e, 2*time.Minute)
	if request := assignRun(t, e); !strings.Contains(request.Prompt, "PR Steward") {
		t.Fatalf("prompt = %q, want PR Steward's", request.Prompt)
	}
}
