package planetest

import (
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/runs"
)

// Succeeded is how a run ends that did its work and names no pull request.
func Succeeded(summary string) runnerv1.Completion {
	return runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}}
}

// NewJob asks for a job of the pipeline "default" on Repository.
func NewJob(key string) *tsunev1.CreateJobRequest {
	return &tsunev1.CreateJobRequest{
		Key: key, Repository: Repository, Pipeline: "default",
		Work: &tsunev1.CreateJobRequest_Prompt{Prompt: "Add a retry to the upload client\n\nSee ENG-142."},
	}
}

// StartJob starts a job for the operator, and fails if the key has one already.
func (p *Plane) StartJob(t testing.TB, request *tsunev1.CreateJobRequest) *tsunev1.Job {
	t.Helper()
	created := Must(t, p.Operator.Jobs.CreateJob, request)
	if !created.Created {
		t.Fatalf("the key %q has a job already", request.Key)
	}
	return created.Job
}

// Job reads a job's page as the operator.
func (p *Plane) Job(t testing.TB, id string) *tsunev1.GetJobResponse {
	t.Helper()
	return Must(t, p.Operator.Jobs.GetJob, &tsunev1.GetJobRequest{JobId: id})
}

// WaitForState waits until a job is in one of these states.
func (p *Plane) WaitForState(t testing.TB, id string, states ...tsunev1.JobState) *tsunev1.GetJobResponse {
	t.Helper()
	var page *tsunev1.GetJobResponse
	eventually(t, "job "+id+" to change its state", func() bool {
		page = p.Job(t, id)
		return slices.Contains(states, page.Job.State)
	})
	return page
}

// Queued waits until each job has a run in the queue.
func (p *Plane) Queued(t testing.TB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		eventually(t, "job "+id+" to queue a run", func() bool {
			return slices.ContainsFunc(p.Job(t, id).Runs, func(run *tsunev1.Run) bool { return run.State == tsunev1.RunState_RUN_STATE_QUEUED })
		})
	}
}

// WaitForChildren waits until a job lists this many jobs under it.
func (p *Plane) WaitForChildren(t testing.TB, id string, count int) []*tsunev1.ChildJob {
	t.Helper()
	var children []*tsunev1.ChildJob
	eventually(t, "job "+id+" to start its linked jobs", func() bool {
		children = p.Job(t, id).Children
		return len(children) == count
	})
	return children
}
