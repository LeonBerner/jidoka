package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// heldFactory adds the pipeline held, whose one step says the job started in
// signals and holds its runner slot until the test releases the job there.
func heldFactory(signals string) func(t *testing.T, directory string) {
	return func(t *testing.T, directory string) {
		step := fmt.Sprintf(`touch %[1]s/started-$JIDOKA_JOB_ID; until test -e %[1]s/release-$JIDOKA_JOB_ID; do sleep 0.1; done`, signals)
		writeFile(t, filepath.Join(directory, "pipelines", "held.yaml"), fmt.Sprintf("description: Holds a runner slot.\ntimeout: 2m\nsteps:\n  - name: held\n    run: '%s'\n", step), 0o600)
	}
}

// With a cap of 1, a project's second job stays queued while its first runs,
// and says it waits for the project's cap, though the runner has a free slot,
// which a job of another project takes. The second job runs once the first ends.
func TestAProjectAtItsCapLeavesItsNextJobQueuedWhileAnotherProjectsJobRuns(t *testing.T) {
	signals := t.TempDir()
	s := startWith(t, options{
		factory:      heldFactory(signals),
		repositories: "[owner/repo, owner/other]",
		config:       "\nprojects:\n  owner/repo:\n    max_running_jobs: 1\n",
		slots:        2,
	})
	started := func(job *jidokav1.Job) func() bool {
		return func() bool {
			_, err := os.Stat(filepath.Join(signals, "started-"+job.Id))
			return err == nil
		}
	}
	release := func(job *jidokav1.Job) {
		writeFile(t, filepath.Join(signals, "release-"+job.Id), "", 0o600)
	}

	first := s.createJobOn(t, "owner/repo", "cap:first", "held", "First")
	eventually(t, "the first job to start", started(first))
	second := s.createJobOn(t, "owner/repo", "cap:second", "held", "Second")
	eventually(t, "the second job's run to be queued", func() bool {
		if started(second)() {
			t.Fatal("the second job started while its project's first job ran")
		}
		_, queued, err := s.runs.QueuedFor(t.Context(), second.Id)
		if err != nil {
			t.Fatal(err)
		}
		return queued
	})
	other := s.createJobOn(t, "owner/other", "cap:other", "held", "Other")
	eventually(t, "the other project's job to start in the free slot", started(other))

	if started(second)() {
		t.Fatal("the second job started while its project's first job ran")
	}
	if waiting := s.job(t, second.Id); waiting.State != jidokav1.JobState_JOB_STATE_QUEUED || waiting.WaitingForProjectCap != 1 {
		t.Fatalf("the second job is %s waiting for a cap of %d, want queued for its project's cap of 1", waiting.State, waiting.WaitingForProjectCap)
	}

	release(first)
	eventually(t, "the second job to start once the first ended", started(second))
	if running := s.job(t, second.Id); running.WaitingForProjectCap != 0 {
		t.Fatalf("the running second job still waits for a cap of %d", running.WaitingForProjectCap)
	}
	release(second)
	release(other)
}
