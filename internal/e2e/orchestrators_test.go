package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// forEachOrchestrator runs a scenario against the built-in engine and against
// the durable orchestrator, which must behave the same.
func forEachOrchestrator(t *testing.T, scenario func(t *testing.T, orchestrator string)) {
	for _, orchestrator := range []string{config.OrchestratorBuiltin, config.OrchestratorDurable} {
		t.Run(orchestrator, func(t *testing.T) { scenario(t, orchestrator) })
	}
}

// startJob starts a job on owner/repo through JobService.CreateJob, as a person does.
func (s *system) startJob(t *testing.T, key, pipeline string) jobstore.Job {
	t.Helper()
	created := s.createPromptJob(t, key, pipeline, "Add a thing\n\nTHE REQUEST")
	job, err := s.store.Job(t.Context(), created.Id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// gatedFactory adds the pipeline gated: it clones, notes a step, waits at a
// gate with gate's settings, and notes a second step once the gate opens.
func gatedFactory(output, gate string) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "gated.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: checkout
    run: gh repo clone "$JIDOKA_REPO" . -- --quiet
  - name: before
    run: echo before >> %[1]s/steps
  - name: approve
    gate:
      message: Go on?
%[2]s
  - name: after
    run: echo after >> %[1]s/steps
`, output, gate), 0o600)
	}
}

func startGated(t *testing.T, orchestrator, gate string) (*system, jobstore.Job) {
	t.Helper()
	output := t.TempDir()
	s := startWith(t, options{orchestrator: orchestrator, factory: gatedFactory(output, gate)})
	s.output = output
	job := s.startJob(t, "api:gated", "gated")
	s.waitForState(t, job.ID, jobs.Waiting)
	return s, job
}

func TestAnApprovedGateRunsTheRestOfThePipeline(t *testing.T) {
	forEachOrchestrator(t, func(t *testing.T, orchestrator string) {
		s, job := startGated(t, orchestrator, "")
		if _, err := s.jobClient().ApproveGate(t.Context(), withToken(connect.NewRequest(&jidokav1.ApproveGateRequest{JobId: job.ID}), s.token)); err != nil {
			t.Fatal(err)
		}
		s.waitForState(t, job.ID, jobs.Done)
		if steps := s.read(t, "steps"); steps != "before\nafter\n" {
			t.Fatalf("steps = %q", steps)
		}
		history, err := s.runs.ForJob(t.Context(), job.ID)
		if err != nil || len(history) != 2 || history[0].Status != runs.Waiting || history[1].Status != runs.Succeeded || history[1].ResumeFromStep != "after" {
			t.Fatalf("runs = %+v, err = %v", history, err)
		}
	})
}

func TestADeniedGateCancelsTheJob(t *testing.T) {
	forEachOrchestrator(t, func(t *testing.T, orchestrator string) {
		s, job := startGated(t, orchestrator, "")
		if _, err := s.jobClient().DenyGate(t.Context(), withToken(connect.NewRequest(&jidokav1.DenyGateRequest{JobId: job.ID, Reason: "Not now."}), s.token)); err != nil {
			t.Fatal(err)
		}
		denied := s.waitForState(t, job.ID, jobs.Cancelled)
		if denied.Gate == nil || denied.Gate.Decision != jobs.Denied {
			t.Fatalf("gate = %+v", denied.Gate)
		}
		if history, err := s.runs.ForJob(t.Context(), job.ID); err != nil || len(history) != 1 {
			t.Fatalf("runs = %+v, err = %v", history, err)
		}
	})
}

func TestAGateThatNobodyAnswersTimesOut(t *testing.T) {
	forEachOrchestrator(t, func(t *testing.T, orchestrator string) {
		s, job := startGated(t, orchestrator, "      timeout: 1s")
		timedOut := s.waitForState(t, job.ID, jobs.Cancelled)
		if timedOut.Gate == nil || timedOut.Gate.Decision != jobs.TimedOut {
			t.Fatalf("gate = %+v", timedOut.Gate)
		}
		if steps := s.read(t, "steps"); steps != "before\n" {
			t.Fatalf("steps = %q", steps)
		}
	})
}

// A cancelled job ends at once, its run ends cancelled, and no run follows it.
func TestCancellingAJobEndsItAndItsRun(t *testing.T) {
	forEachOrchestrator(t, func(t *testing.T, orchestrator string) {
		output := t.TempDir()
		s := startWith(t, options{orchestrator: orchestrator, factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines", "slow.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
steps:
  - name: wait
    run: touch %[1]s/started; while [ ! -f %[1]s/release ]; do sleep 0.05; done
`, output), 0o600)
		}})
		job := s.startJob(t, "api:slow", "slow")
		eventually(t, "the step to start", func() bool {
			_, err := os.Stat(filepath.Join(output, "started"))
			return err == nil
		})
		if _, err := s.jobClient().CancelJob(t.Context(), withToken(connect.NewRequest(&jidokav1.CancelJobRequest{JobId: job.ID}), s.token)); err != nil {
			t.Fatal(err)
		}
		s.waitForState(t, job.ID, jobs.Cancelled)
		// The step ends before the runner's next heartbeat would stop it.
		writeFile(t, filepath.Join(output, "release"), "", 0o600)
		eventually(t, "the run to end cancelled", func() bool {
			history, err := s.runs.ForJob(t.Context(), job.ID)
			return err == nil && len(history) == 1 && history[0].Status == runs.Cancelled
		})
	})
}

// A run whose step fails is retried after its pipeline's backoff, and the job
// ends as its retry does.
func TestAFailedRunIsRetriedAfterItsBackoff(t *testing.T) {
	forEachOrchestrator(t, func(t *testing.T, orchestrator string) {
		output := t.TempDir()
		s := startWith(t, options{orchestrator: orchestrator, factory: func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "pipelines", "flaky.yaml"), fmt.Sprintf(`description: Test.
timeout: 5m
retry:
  run_failed: { retries: 1, backoff: 1s }
steps:
  - name: flaky
    run: test -f %[1]s/failed || { touch %[1]s/failed; exit 1; }
`, output), 0o600)
		}})
		job := s.startJob(t, "api:flaky", "flaky")
		s.waitForState(t, job.ID, jobs.Done)
		history, err := s.runs.ForJob(t.Context(), job.ID)
		if err != nil || len(history) != 2 || history[0].Status != runs.Failed || history[1].Status != runs.Succeeded {
			t.Fatalf("runs = %+v, err = %v; want a failed run and its retry", history, err)
		}
		if waited := history[1].StartedAt.Sub(*history[0].EndedAt); waited < time.Second {
			t.Fatalf("the retry started %s after the failed run ended, before its 1s backoff", waited)
		}
	})
}
