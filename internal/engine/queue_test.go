package engine

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// waitsForAGPU is testPipeline on runners labelled gpu, which waits for one at
// most timeout.
func waitsForAGPU(timeout time.Duration) factory.Pipeline {
	pipeline := testPipeline()
	pipeline.RunsOn, pipeline.QueueTimeout = []string{"gpu"}, timeout
	return pipeline
}

// withQueueTimeout is pipeline, waiting at most timeout for a runner.
func withQueueTimeout(pipeline factory.Pipeline, timeout time.Duration) factory.Pipeline {
	pipeline.QueueTimeout = timeout
	return pipeline
}

// clockAt sets the clock of e, its stores and its fleet to read *now.
func clockAt(e *Engine, now *time.Time) {
	clock := func() time.Time { return *now }
	e.now = clock
	e.Store.SetClock(clock)
	e.Runs.SetClock(clock)
	e.Fleet.SetClock(clock)
}

// queuedRun is the run the job waits for a runner with.
func queuedRun(t *testing.T, e *Engine, jobID string) runstore.Run {
	t.Helper()
	run, queued, err := e.Runs.QueuedFor(t.Context(), jobID)
	if err != nil || !queued {
		t.Fatalf("job %s has no queued run: %v", jobID, err)
	}
	return run
}

// onlyRun is the job's one run.
func onlyRun(t *testing.T, e *Engine, jobID string) runstore.Run {
	t.Helper()
	history, err := e.Runs.ForJob(t.Context(), jobID)
	if err != nil || len(history) != 1 {
		t.Fatalf("runs = %+v, err = %v; want one", history, err)
	}
	return history[0]
}

// A run no runner takes fails its job once its queue timeout passes, and not
// before, and the job says what no online runner offered.
func TestAJobFailsWhenNoRunnerTakesItsRunInTime(t *testing.T) {
	steps := runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: 1}
	for _, test := range []struct {
		name     string
		pipeline factory.Pipeline
		runner   *runnerv1.Hello
		// busy has the runner take a run of another job first.
		busy bool
		why  string
	}{
		{"no runner is online", withQueueTimeout(testPipeline(), 30*time.Minute), nil, false, "no runner was online"},
		{"no runner has its label", waitsForAGPU(30 * time.Minute), &runnerv1.Hello{Harnesses: steps.Harnesses, Labels: []string{"arm64"}, Kind: "local", Slots: 1}, false, "no online runner has label gpu"},
		{"no runner has its harness", func() factory.Pipeline {
			pipeline := withQueueTimeout(testPipeline(), 30*time.Minute)
			pipeline.Steps[1].Run = "jidoka agent implement"
			return pipeline
		}(), &runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness, "claude"}, Probed: true, Kind: "local", Slots: 1}, false, "no online runner has harness codex"},
		{"no runner gives its isolation", func() factory.Pipeline {
			pipeline := withQueueTimeout(testPipeline(), 30*time.Minute)
			pipeline.Isolation = runnerv1.IsolationGVisor
			return pipeline
		}(), &runnerv1.Hello{Harnesses: steps.Harnesses, Isolation: runnerv1.IsolationContainer, Kind: "docker", Slots: 1}, false, "no online runner has at least gvisor isolation"},
		{"every runner that could take it is busy", withQueueTimeout(testPipeline(), 30*time.Minute), &steps, true, "every online runner that could take it was busy"},
		{"a runner that could take it does not ask", withQueueTimeout(testPipeline(), 30*time.Minute), &steps, false, "no runner that could take it asked for it"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			e.Factory.Pipelines["default"] = test.pipeline
			e.Factory.Agents = map[string]harness.Agent{"implement": {Name: "implement", Harness: "codex"}}
			now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
			clockAt(e, &now)
			if test.busy {
				occupy(t, e, "runner-1", *test.runner)
			}
			job := newJob(t, e, "api")
			advance(t, e, job.ID)
			deadline := queuedRun(t, e, job.ID).QueueTimeoutAt
			if want := now.Add(30 * time.Minute); deadline == nil || !deadline.Equal(want) {
				t.Fatalf("the run must be taken by %v, want %s", deadline, want)
			}

			now = deadline.Add(-time.Minute)
			if next, err := e.Advance(t.Context(), job.ID); err != nil || next.Wait != time.Minute {
				t.Fatalf("a minute before the timeout, the workflow waits %s (err %v), want a minute", next.Wait, err)
			}
			if got := state(t, e, job.ID); got != jobs.Working {
				t.Fatalf("a minute before the timeout the job is %s", got)
			}

			now = *deadline
			if test.runner != nil {
				if err := e.Fleet.RecordRunner(t.Context(), "runner-1", *test.runner); err != nil {
					t.Fatal(err)
				}
			}
			advance(t, e, job.ID)
			if got := state(t, e, job.ID); got != jobs.Failed {
				t.Fatalf("once the timeout passed the job is %s, want failed", got)
			}
			want := "No runner took the run within its 30m queue timeout, because " + test.why + "."
			if got := lastMessage(t, e, job.ID); got != want {
				t.Fatalf("message = %q, want %q", got, want)
			}
			if run := onlyRun(t, e, job.ID); run.Status != runs.Cancelled || run.EndedAt == nil || !run.EndedAt.Equal(now) {
				t.Fatalf("run = %+v, want cancelled now and no retry", run)
			}
			if events := eventsOf(t, e, job.ID); events[eventsv1.QueueTimedOut] != 1 {
				t.Fatalf("events = %v", events)
			}
		})
	}
}

// A runner that claims a run a moment before its queue timeout passes keeps
// it, and the run ends as any other.
func TestARunClaimedJustBeforeItsQueueTimeoutRunsOn(t *testing.T) {
	e := newEngine(t)
	e.Factory.Pipelines["default"] = withQueueTimeout(testPipeline(), 30*time.Minute)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	clockAt(e, &now)
	job := newJob(t, e, "api")
	advance(t, e, job.ID)
	run := queuedRun(t, e, job.ID)

	now = run.QueueTimeoutAt.Add(-time.Millisecond)
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil || request.RunID != run.ID {
		t.Fatalf("request = %+v, err = %v", request, err)
	}
	now = run.QueueTimeoutAt.Add(time.Hour)
	advance(t, e, job.ID)
	if _, err := e.Store.TimeOutQueue(t.Context(), run.ID, jobs.QueueTimedOut{}, now); !errors.Is(err, runstore.ErrNotQueued) {
		t.Fatalf("timing out a claimed run = %v, want %v", err, runstore.ErrNotQueued)
	}
	if got := state(t, e, job.ID); got != jobs.Working {
		t.Fatalf("job = %s, want working", got)
	}
	if err := e.Complete(t.Context(), request.RunID, succeed(runnerv1.OutcomeNoChange, "Done.")); err != nil {
		t.Fatal(err)
	}
	if got := state(t, e, job.ID); got != jobs.Done {
		t.Fatalf("job = %s, want done", got)
	}
}

// A claim and a queue timeout of the same run at the same moment leave one of
// them done: the run runs and its job works, or the run is cancelled and its
// job failed. Never both, and never neither.
func TestAClaimAndAQueueTimeoutAtOnceHaveOneWinner(t *testing.T) {
	e := newEngine(t)
	e.Factory.Pipelines["default"] = withQueueTimeout(testPipeline(), time.Minute)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	clockAt(e, &now)
	outcomes := map[string]int{}
	for i := range 20 {
		job := newJob(t, e, fmt.Sprint("api-", i))
		advance(t, e, job.ID)
		now = queuedRun(t, e, job.ID).QueueTimeoutAt.Add(time.Second)
		var request *runnerv1.RunRequest
		var claimErr, timeoutErr error
		var both sync.WaitGroup
		both.Go(func() {
			request, claimErr = e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
		})
		both.Go(func() { _, timeoutErr = e.expireQueue(t.Context(), job.ID) })
		both.Wait()
		if claimErr != nil || timeoutErr != nil {
			t.Fatalf("claim: %v, timeout: %v", claimErr, timeoutErr)
		}
		run, got := onlyRun(t, e, job.ID), state(t, e, job.ID)
		switch {
		case request != nil && request.RunID == run.ID && run.Status == runs.Running && got == jobs.Working:
			outcomes["claimed"]++
			if err := e.Complete(t.Context(), request.RunID, succeed(runnerv1.OutcomeNoChange, "Done.")); err != nil {
				t.Fatal(err)
			}
		case request == nil && run.Status == runs.Cancelled && got == jobs.Failed:
			outcomes["timed out"]++
		default:
			t.Fatalf("round %d: request %+v, run %s, job %s", i, request, run.Status, got)
		}
	}
	t.Logf("outcomes: %v", outcomes)
}

// Every run a job queues waits for a runner no longer than the queue timeout:
// its first, a retry, a rerun, a resumed run and a merge gate run.
func TestEveryKindOfRunHasAQueueTimeout(t *testing.T) {
	for _, test := range []struct {
		name string
		// queue takes a new job of e to where its workflow has queued the run
		// of this kind, and returns the job's ID.
		queue func(t *testing.T, e *Engine, now *time.Time) string
	}{
		{"a first run", func(t *testing.T, e *Engine, _ *time.Time) string {
			job := newJob(t, e, "api")
			advance(t, e, job.ID)
			return job.ID
		}},
		{"a retry after a lost runner", func(t *testing.T, e *Engine, now *time.Time) string {
			job := newJob(t, e, "api")
			loseRunner(t, e, assignRun(t, e))
			*now = jobOf(t, e, job.ID).RetryAt.Add(time.Second)
			advance(t, e, job.ID)
			return job.ID
		}},
		{"a rerun", func(t *testing.T, e *Engine, _ *time.Time) string {
			job := newJob(t, e, "api")
			if err := e.Complete(t.Context(), assignRun(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Done.")); err != nil {
				t.Fatal(err)
			}
			if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
			advance(t, e, job.ID)
			return job.ID
		}},
		{"a resumed run", func(t *testing.T, e *Engine, _ *time.Time) string {
			job := newJob(t, e, "api")
			failed := runnerv1.Completion{State: string(runs.Failed), Error: "exit 1", FailedStep: "work", Checkpoint: &runnerv1.Checkpoint{FailedStep: "work", HeadSHA: "abc123", BaseRef: "origin/main"}}
			if err := e.Complete(t.Context(), assignRun(t, e).RunID, failed); err != nil {
				t.Fatal(err)
			}
			if _, err := e.Store.RerunFromStep(t.Context(), job.ID, "alice", "work"); err != nil {
				t.Fatal(err)
			}
			advance(t, e, job.ID)
			if run := queuedRun(t, e, job.ID); run.ResumeFromStep != "work" {
				t.Fatalf("the queued run resumes from %q, want work", run.ResumeFromStep)
			}
			return job.ID
		}},
		{"a merge gate run", func(t *testing.T, e *Engine, _ *time.Time) string {
			e.Factory.Pipelines["default"] = withQueueTimeout(mergingPipeline(), 30*time.Minute)
			judgedPull(e)
			job := newJob(t, e, "api")
			opened(t, e, assignRun(t, e))
			advance(t, e, job.ID)
			if run := queuedRun(t, e, job.ID); run.Head != "sha1" {
				t.Fatalf("the queued run judges head %q, want a merge gate run of sha1", run.Head)
			}
			return job.ID
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			e.Factory.Pipelines["default"] = withQueueTimeout(testPipeline(), 30*time.Minute)
			now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
			clockAt(e, &now)
			jobID := test.queue(t, e, &now)
			run := queuedRun(t, e, jobID)
			if run.QueueTimeoutAt == nil || !run.QueueTimeoutAt.Equal(run.QueuedAt.Add(30*time.Minute)) {
				t.Fatalf("run queued at %v must be taken by %v, want 30m later", run.QueuedAt, run.QueueTimeoutAt)
			}
			now = *run.QueueTimeoutAt
			advance(t, e, jobID)
			if got := jobOf(t, e, jobID); got.State != jobs.Failed || !strings.HasPrefix(lastMessage(t, e, jobID), "No runner took the run within its 30m queue timeout") {
				t.Fatalf("job = %s, message %q", got.State, lastMessage(t, e, jobID))
			}
		})
	}
}

// A pipeline's queue_timeout wins over the install's. A run keeps the queue
// timeout it was queued with, so a reload changes only the runs queued after
// it, and with neither set a run waits for a runner without limit.
func TestAQueueTimeoutComesFromThePipelineOrTheInstall(t *testing.T) {
	e := newEngine(t)
	e.QueueTimeout = time.Hour
	e.Factory.Pipelines["quick"] = withQueueTimeout(testPipeline(), 10*time.Minute)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	clockAt(e, &now)
	waitsFor := func(pipeline, key string) time.Duration {
		t.Helper()
		job, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "Title", Body: "THE REQUEST", Agent: pipeline, CreatedBy: "alice", SourceKey: "api:" + key})
		if err != nil {
			t.Fatal(err)
		}
		advance(t, e, job.ID)
		run := queuedRun(t, e, job.ID)
		if run.QueueTimeoutAt == nil {
			return 0
		}
		return run.QueueTimeoutAt.Sub(*run.QueuedAt)
	}
	if got := waitsFor("default", "install"); got != time.Hour {
		t.Errorf("a run of a pipeline that names no queue timeout waits %s, want the install's hour", got)
	}
	if got := waitsFor("quick", "pipeline"); got != 10*time.Minute {
		t.Errorf("a run of a pipeline with queue_timeout: 10m waits %s", got)
	}
	queued := newJob(t, e, "before-reload")
	advance(t, e, queued.ID)
	e.Reload(e.Factory, e.RunTimeout, 0, e.Handle, e.AutoMerge, e.StewardRetries, e.Forges)
	if got := waitsFor("default", "unlimited"); got != 0 {
		t.Errorf("with no queue timeout a run waits %s, want no limit", got)
	}
	if run := queuedRun(t, e, queued.ID); !run.QueueTimeoutAt.Equal(run.QueuedAt.Add(time.Hour)) {
		t.Errorf("a reload moved the queue timeout of a queued run to %v", run.QueueTimeoutAt)
	}
}

// A run with no queue timeout waits for a runner as long as it takes.
func TestARunWithNoQueueTimeoutWaitsAsLongAsItTakes(t *testing.T) {
	e := newEngine(t)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	clockAt(e, &now)
	job := newJob(t, e, "api")
	advance(t, e, job.ID)
	now = now.AddDate(1, 0, 0)
	advance(t, e, job.ID)
	if got, run := state(t, e, job.ID), queuedRun(t, e, job.ID); got != jobs.Working || run.QueueTimeoutAt != nil {
		t.Fatalf("a year on the job is %s, its run %+v", got, run)
	}
}
