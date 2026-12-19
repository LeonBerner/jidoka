package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// A job over budget shows what it went over, and a person runs it again with a
// higher budget, which the job then shows and its next run gets.
func TestAPersonRunsAJobOverBudgetAgainWithAHigherBudget(t *testing.T) {
	f := newFixture(t)
	tokens := int64(1000)
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Budget: &runnerv1.Budget{Tokens: &tokens}, Steps: []runnerv1.Step{
			{Name: "checkout", Run: "true"}, {Name: "implement", Run: "true"},
		}}},
		Files: map[string]string{},
	}
	f.server.factory = loaded
	f.server.engine.Factory = loaded
	assign := func(id string) *runnerv1.RunRequest {
		t.Helper()
		advance(t, f.server.engine, id)
		request, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
		if err != nil || request == nil {
			t.Fatalf("Assign = %+v, %v", request, err)
		}
		return request
	}
	rerun := func(id string, budget *jidokav1.Budget) (*jidokav1.Job, error) {
		response, err := f.jobClient().RerunJob(t.Context(), withToken(connect.NewRequest(&jidokav1.RerunJobRequest{JobId: id, Budget: budget}), f.token))
		if err != nil {
			return nil, err
		}
		return response.Msg.Job, nil
	}

	job := f.assign(t, "over-budget")
	first := assign(job.ID)
	f.mustComplete(t, f.token, first.RunID, runnerv1.Completion{
		State: string(runs.Failed), Error: "step implement: over budget", FailedStep: "implement", Tokens: new(int64(1200)),
		OverBudget: &runnerv1.OverBudget{Scope: runnerv1.ScopeJob, Unit: runnerv1.UnitTokens, Limit: 1000, Spent: 1200, Step: "implement"},
	})
	over := f.jobDetail(t, job.ID).Job
	if over.State != jidokav1.JobState_JOB_STATE_FAILED || over.GetOverBudget().GetSpent() != 1200 || over.GetOverBudget().GetLimit() != 1000 || over.GetOverBudget().GetStep() != "implement" {
		t.Fatalf("job = %v, want it failed over its budget", over)
	}

	if _, err := rerun(job.ID, &jidokav1.Budget{Tokens: new(int64(-1))}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a negative budget: err = %v, want INVALID_ARGUMENT", err)
	}
	again, err := rerun(job.ID, &jidokav1.Budget{Tokens: new(int64(2000))})
	if err != nil || again.OverBudget != nil || again.GetBudget().GetTokens() != 2000 {
		t.Fatalf("job = %v, %v; want it running again with a budget of 2000 tokens", again, err)
	}
	if second := assign(job.ID); second.Budget == nil || *second.Budget.Tokens != 2000 {
		t.Fatalf("the next run's budget = %v, want 2000 tokens", second.Budget)
	}
}
