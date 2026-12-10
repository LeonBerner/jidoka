package e2e

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// gpuFactory adds the pipeline gpu: the default pipeline on runners labelled
// gpu, which waits for one at most timeout. The test's runner has no labels.
func gpuFactory(timeout time.Duration) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		writeFile(t, filepath.Join(directory, "pipelines", "gpu.yaml"), fmt.Sprintf(`description: The default pipeline on a GPU.
extends: default
runs_on: [gpu]
queue_timeout: %s
`, timeout), 0o600)
	}
}

// startGPUJob starts a job on the gpu pipeline once the system's runner is
// online, and returns it with its queued run.
func startGPUJob(t *testing.T, timeout time.Duration) (*system, jobstore.Job, runstore.Run) {
	t.Helper()
	s := startWith(t, options{claude: claudeScript, factory: gpuFactory(timeout)})
	runners := fleet.New(s.db, s.runs)
	eventually(t, "the runner to say hello", func() bool {
		listed, err := runners.Runners(t.Context())
		return err == nil && len(fleet.Online(listed, time.Now())) == 1
	})
	job := s.startJob(t, "api:gpu", "gpu")
	var queued runstore.Run
	eventually(t, "the job's run to be queued", func() bool {
		found, ok, err := s.runs.QueuedFor(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		queued = found
		return ok
	})
	if queued.QueueTimeoutAt == nil || !queued.QueueTimeoutAt.Equal(queued.QueuedAt.Add(timeout)) {
		t.Fatalf("run queued at %v must be taken by %v, want %s later", queued.QueuedAt, queued.QueueTimeoutAt, timeout)
	}
	return s, job, queued
}

// failure is the last message a job posted, which its page shows as why it failed.
func (s *system) failure(t *testing.T, jobID string) string {
	t.Helper()
	entries, err := s.store.Entries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	for index := len(entries) - 1; index >= 0; index-- {
		if entries[index].Kind == jobstore.EntryMessage {
			return entries[index].Body
		}
	}
	return ""
}

// A job whose run no online runner can take fails once the run's queue
// timeout passes, and says which label it waited for.
func TestAJobWhoseRunNoRunnerTakesFailsAtItsQueueTimeout(t *testing.T) {
	s, job, queued := startGPUJob(t, 2*time.Second)
	s.waitForState(t, job.ID, jobs.Failed)
	want := "No runner took the run within its 2s queue timeout, because no online runner has label gpu."
	if got := s.failure(t, job.ID); got != want {
		t.Fatalf("failure = %q, want %q", got, want)
	}
	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 1 || history[0].ID != queued.ID || history[0].Status != runs.Cancelled || history[0].StartedAt != nil {
		t.Fatalf("runs = %+v, err = %v; want the one run, cancelled before it started, and no retry", history, err)
	}
	if history[0].EndedAt.Before(*queued.QueueTimeoutAt) {
		t.Fatalf("the run ended at %s, before its queue timeout at %s", history[0].EndedAt, queued.QueueTimeoutAt)
	}
}

// A restart of the control plane while a run waits for a runner neither resets
// nor loses its queue timeout: the job fails when the run was due, not a whole
// timeout after the restart.
func TestARestartKeepsTheQueueTimeoutOfAWaitingRun(t *testing.T) {
	const timeout = 6 * time.Second
	s, job, queued := startGPUJob(t, timeout)
	time.Sleep(time.Until(queued.QueueTimeoutAt.Add(-timeout / 2)))
	s.restart(t)
	restarted := time.Now()

	s.waitForState(t, job.ID, jobs.Failed)
	ended, err := s.runs.Get(t.Context(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ended.QueueTimeoutAt.Equal(*queued.QueueTimeoutAt) || ended.Status != runs.Cancelled {
		t.Fatalf("run after the restart = %+v, want it cancelled at its queue timeout %s", ended, queued.QueueTimeoutAt)
	}
	if ended.EndedAt.Before(*queued.QueueTimeoutAt) || !ended.EndedAt.Before(restarted.Add(timeout)) {
		t.Fatalf("the run ended at %s; its queue timeout was %s and the restart at %s", ended.EndedAt, queued.QueueTimeoutAt, restarted)
	}
	if got := s.failure(t, job.ID); !strings.Contains(got, "no online runner has label gpu") {
		t.Fatalf("failure = %q", got)
	}
}
