package engine

import (
	"context"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// capAt gives owner/repo a cap of limit running jobs on e.
func capAt(e *Engine, limit int) {
	e.ProjectCaps = func(context.Context) (jobstore.ProjectCaps, error) {
		return jobstore.ProjectCaps{"owner/repo": limit}, nil
	}
}

// assignNext is the run e gives a runner of the steps harness now, or nil.
func assignNext(t *testing.T, e *Engine) *runnerv1.RunRequest {
	t.Helper()
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// A job at its project's cap still has its merge gate run claimed, before an
// older run of another job of the project, which waits for the place.
func TestAMergeGateRunOfAJobAtItsProjectsCapIsClaimed(t *testing.T) {
	e := newMergingEngine(t)
	capAt(e, 1)
	judgedPull(e)
	holder := newJob(t, e, "api:holder")
	first := assignRun(t, e)
	if first.JobID != holder.ID {
		t.Fatalf("the first run is of %s, want %s", first.JobID, holder.ID)
	}
	waiting := newJob(t, e, "api:waiting")
	queueRuns(t, e)
	opened(t, e, first)
	queueRuns(t, e)

	gate := assignNext(t, e)
	if gate == nil || gate.JobID != holder.ID || gate.HeadSHA != "sha1" {
		t.Fatalf("assigned %+v, want the merge gate run of %s at sha1", gate, holder.ID)
	}
	if next := assignNext(t, e); next != nil {
		t.Fatalf("assigned a run of %s, which waits for its project's place", next.JobID)
	}
	if run := queuedRun(t, e, waiting.ID); run.Status != runs.Queued {
		t.Fatalf("the waiting job's run is %s", run.Status)
	}
}

// A run that waits for its project's cap past its queue timeout fails its job,
// which says that the project was at its cap.
func TestARunThatWaitsForItsProjectsCapFailsNamingIt(t *testing.T) {
	e := newEngine(t)
	e.Factory.Pipelines["default"] = withQueueTimeout(testPipeline(), 30*time.Minute)
	capAt(e, 1)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	clockAt(e, &now)
	holder := newJob(t, e, "api:holder")
	if run := assignRun(t, e); run.JobID != holder.ID {
		t.Fatalf("the first run is of %s, want %s", run.JobID, holder.ID)
	}
	waiting := newJob(t, e, "api:waiting")
	advance(t, e, waiting.ID)
	if next := assignNext(t, e); next != nil {
		t.Fatalf("assigned a run of %s past its project's cap", next.JobID)
	}

	now = now.Add(30 * time.Minute)
	if err := e.Fleet.RecordRunner(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: 2}); err != nil {
		t.Fatal(err)
	}
	advance(t, e, waiting.ID)
	if got := state(t, e, waiting.ID); got != jobs.Failed {
		t.Fatalf("once the timeout passed the job is %s, want failed", got)
	}
	want := "No runner took the run within its 30m queue timeout, because owner/repo was at its cap of 1 running job."
	if got := lastMessage(t, e, waiting.ID); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
