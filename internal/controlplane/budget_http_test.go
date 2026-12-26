package controlplane_test

import (
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestAPersonRunsAJobOverBudgetAgainWithAHigherBudget(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(factory.Pipeline{
		Name: "default", Budget: &runnerv1.Budget{Tokens: new(int64(1000))},
		Steps: []runnerv1.Step{{Name: "checkout", Run: "true"}, {Name: "implement", Run: "true"}},
	})})
	runner := p.NewRunner(t, "runner-1")
	rerun := func(id string, budget *tsunev1.Budget) (*tsunev1.RerunJobResponse, error) {
		return planetest.Call(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: id, Budget: budget})
	}

	job := p.StartJob(t, planetest.NewJob("over-budget"))
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
		State: string(runs.Failed), Error: "step implement: over budget", FailedStep: "implement", Tokens: new(int64(1200)),
		OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 1000, Spent: 1200, Step: "implement"},
	})
	over := p.Job(t, job.Id).Job
	if over.State != tsunev1.JobState_JOB_STATE_FAILED || over.GetOverBudget().GetSpent() != 1200 || over.GetOverBudget().GetLimit() != 1000 || over.GetOverBudget().GetStep() != "implement" {
		t.Fatalf("job = %v, want it failed over its budget", over)
	}

	if _, err := rerun(job.Id, &tsunev1.Budget{Tokens: new(int64(-1))}); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a negative budget: err = %v, want INVALID_ARGUMENT", err)
	}
	again, err := rerun(job.Id, &tsunev1.Budget{Tokens: new(int64(2000))})
	if err != nil || again.Job.OverBudget != nil || again.Job.GetBudget().GetTokens() != 2000 {
		t.Fatalf("job = %v, %v; want it running again with a budget of 2000 tokens", again, err)
	}
	if second := runner.Next(t); second.Budget == nil || *second.Budget.Tokens != 2000 {
		t.Fatalf("the next run's budget = %v, want 2000 tokens", second.Budget)
	}
}
