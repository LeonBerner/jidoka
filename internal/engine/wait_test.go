package engine

import (
	"fmt"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/harness"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// stepsRunner is the hello of a runner of the steps harness with one slot and
// these labels.
func stepsRunner(labels ...string) runnerv1.Hello {
	return runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Labels: labels, Kind: "local", Slots: 1}
}

// sayHello records that runner said hello now.
func sayHello(t *testing.T, e *Engine, runner string, hello runnerv1.Hello) {
	t.Helper()
	if err := e.Fleet.RecordRunner(t.Context(), runner, hello); err != nil {
		t.Fatal(err)
	}
}

// occupy has runner say hello and take the run of a job of its own.
func occupy(t *testing.T, e *Engine, runner string, hello runnerv1.Hello) {
	t.Helper()
	sayHello(t, e, runner, hello)
	held := newJob(t, e, jobstore.NewJob{Source: "held by " + runner})
	advance(t, e, held.ID)
	if request, err := e.Assign(t.Context(), runner, hello); err != nil || request == nil || request.JobID != held.ID {
		t.Fatalf("%s took %+v (err %v), want the run of %s", runner, request, err, held.ID)
	}
}

// waitingJob is a job of e whose workflow has queued its run.
func waitingJob(t *testing.T, e *Engine) string {
	t.Helper()
	job := newJob(t, e, jobstore.NewJob{Source: "waiting"})
	advance(t, e, job.ID)
	return job.ID
}

// askFree has each online runner with a free slot ask for a run, as runners
// do, and says whether one of them took the job's queued run.
func askFree(t *testing.T, e *Engine, jobID string) bool {
	t.Helper()
	_, queued, err := e.Runs.QueuedFor(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	runners, err := e.Fleet.Runners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	running, err := e.Runs.Running(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	taken := map[string]int{}
	for _, held := range running {
		taken[held.Runner]++
	}
	for _, runner := range fleet.Online(runners, e.now()) {
		if taken[runner.Name] >= runner.Slots {
			continue
		}
		hello := runnerv1.Hello{Harnesses: runner.Harnesses, Labels: runner.Labels, Isolation: runner.Isolation, Probed: runner.Probed, Kind: runner.Kind, Slots: runner.Slots}
		if _, err := e.Assign(t.Context(), runner.Name, hello); err != nil {
			t.Fatal(err)
		}
	}
	_, still, err := e.Runs.QueuedFor(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	return queued && !still
}

// Wait says what holds a queued job back, and names nothing exactly when a
// runner that is online and free takes the job's run as soon as it asks.
func TestWaitSaysWhatHoldsAQueuedJobBack(t *testing.T) {
	start := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name string
		// queue sets the fleet and the factory, and returns the job that waits.
		queue func(t *testing.T, e *Engine) string
		want  []WaitReason
	}{
		{"nothing holds it back", func(t *testing.T, e *Engine) string {
			sayHello(t, e, "runner-1", stepsRunner())
			return waitingJob(t, e)
		}, nil},
		{"no runner is online", func(t *testing.T, e *Engine) string {
			return waitingJob(t, e)
		}, []WaitReason{NoRunnerOnline{}}},
		{"no runner has its label", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"] = waitsForAGPU(0)
			sayHello(t, e, "runner-1", stepsRunner("arm64"))
			return waitingJob(t, e)
		}, []WaitReason{RunnerLacks{fleet.Needs{Labels: []string{"gpu"}}}}},
		{"no runner has its harness", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"].Steps[1].Run = "jidoka agent implement"
			hello := stepsRunner()
			hello.Harnesses, hello.Probed = append(hello.Harnesses, "claude"), true
			sayHello(t, e, "runner-1", hello)
			return waitingJob(t, e)
		}, []WaitReason{RunnerLacks{fleet.Needs{Harnesses: []string{"codex"}}}}},
		{"a runner that did not look up its harnesses may have it", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"].Steps[1].Run = "jidoka agent implement"
			sayHello(t, e, "runner-1", stepsRunner())
			return waitingJob(t, e)
		}, nil},
		{"no runner gives its isolation", func(t *testing.T, e *Engine) string {
			pipeline := e.Factory.Pipelines["default"]
			pipeline.Isolation = runnerv1.IsolationGVisor
			e.Factory.Pipelines["default"] = pipeline
			hello := stepsRunner()
			hello.Isolation = runnerv1.IsolationContainer
			sayHello(t, e, "runner-1", hello)
			return waitingJob(t, e)
		}, []WaitReason{RunnerLacks{fleet.Needs{Isolation: runnerv1.IsolationGVisor}}}},
		{"a merge gate run needs only the harnesses of its own steps", func(t *testing.T, e *Engine) string {
			pipeline := mergingPipeline()
			pipeline.Steps[1].Run = "jidoka agent implement"
			e.Factory.Pipelines["default"] = pipeline
			judgedPull(e)
			job := newJob(t, e, jobstore.NewJob{Source: "judged"})
			opened(t, e, assignRun(t, e))
			advance(t, e, job.ID)
			if run := queuedRun(t, e, job.ID); run.Head != "sha1" {
				t.Fatalf("the queued run judges head %q, want a merge gate run of sha1", run.Head)
			}
			hello := stepsRunner()
			hello.Probed = true
			sayHello(t, e, "runner-1", hello)
			return job.ID
		}, nil},
		{"a run claimed only to fail needs nothing", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"] = waitsForAGPU(0)
			sayHello(t, e, "runner-1", stepsRunner())
			job := waitingJob(t, e)
			delete(e.Factory.Pipelines, "default")
			return job
		}, nil},
		{"every runner that could take it is busy", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"] = waitsForAGPU(0)
			occupy(t, e, "runner-1", stepsRunner("gpu"))
			sayHello(t, e, "runner-2", stepsRunner("arm64"))
			return waitingJob(t, e)
		}, []WaitReason{RunnersBusy{Runners: []string{"runner-1"}}}},
		{"its project is at its cap", func(t *testing.T, e *Engine) string {
			capAt(e, 1)
			hello := stepsRunner()
			hello.Slots = 2
			occupy(t, e, "runner-1", hello)
			return waitingJob(t, e)
		}, []WaitReason{ProjectCap{jobstore.PlaceWait{Repo: "owner/repo", Cap: 1, Held: 1}}}},
		{"its project is at its cap and every runner is busy", func(t *testing.T, e *Engine) string {
			capAt(e, 1)
			occupy(t, e, "runner-1", stepsRunner())
			return waitingJob(t, e)
		}, []WaitReason{ProjectCap{jobstore.PlaceWait{Repo: "owner/repo", Cap: 1, Held: 1}}, RunnersBusy{Runners: []string{"runner-1"}}}},
		{"it waits out the backoff of its retry", func(t *testing.T, e *Engine) string {
			e.Factory.Pipelines["default"] = retryingPipeline("default", factory.Retry{RunFailed: every(1, time.Minute)})
			job := newJob(t, e, jobstore.NewJob{Source: "retried"})
			failRun(t, e, assignRun(t, e))
			sayHello(t, e, "runner-1", stepsRunner())
			return job.ID
		}, []WaitReason{RetryBackoff{At: start.Add(time.Minute)}}},
		{"its eval candidate cannot be read for a moment", func(t *testing.T, e *Engine) string {
			candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
			if err != nil {
				t.Fatal(err)
			}
			job := newEvalJob(t, e, candidate.Snapshot)
			advance(t, e, job.ID)
			unreachable := databasetest.OpenSQLite(t)
			if err := unreachable.Close(); err != nil {
				t.Fatal(err)
			}
			e.Snapshots, e.configs = factory.NewStore(unreachable, e.Store), configCache{}
			sayHello(t, e, "runner-1", stepsRunner())
			return job.ID
		}, []WaitReason{CandidateUnread{}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			e.QueueTimeout = 30 * time.Minute
			e.Factory.Agents = map[string]harness.Agent{"implement": {Name: "implement", Harness: "codex"}}
			now := start
			clockAt(e, &now)
			jobID := test.queue(t, e)

			wait, err := e.Wait(t.Context(), jobOf(t, e, jobID))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := fmt.Sprintf("%#v", wait.Reasons), fmt.Sprintf("%#v", test.want); got != want {
				t.Fatalf("reasons = %s\nwant %s", got, want)
			}
			_, queued, err := e.Runs.QueuedFor(t.Context(), jobID)
			if err != nil {
				t.Fatal(err)
			}
			if failsAt := start.Add(30 * time.Minute); queued != (wait.FailsAt != nil && wait.FailsAt.Equal(failsAt)) {
				t.Fatalf("fails at %v, want %v while a run is queued", wait.FailsAt, failsAt)
			}
			if taken := askFree(t, e, jobID); taken != (len(wait.Reasons) == 0) {
				t.Fatalf("a free runner took the run: %v, but the wait names %v", taken, wait.Reasons)
			}
		})
	}
}
